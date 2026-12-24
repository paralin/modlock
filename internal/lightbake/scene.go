// Package lightbake lights a compiled map: it traces the light every surface
// receives, directly and after bouncing, and writes the lightmaps and light
// probes the map compiler packs into the map.
//
// It reads the scene files the map compiler writes for its lighting tool and
// writes the images that tool would, so it stands in for the tool. All light
// is traced on the GPU against one acceleration structure.
package lightbake

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"

	"github.com/paralin/modlock/source2/kv3"
	"github.com/pkg/errors"
)

// none marks an atlas texel no triangle covers, and a lightmapped triangle.
const none = ^uint32(0)

// vec3 is a point, a direction or a linear RGB color.
type vec3 = [3]float32

// vec2 is an atlas coordinate, in texels.
type vec2 = [2]float32

// triangle is one surface triangle as the shaders read it.
type triangle struct {
	// Position is each corner's place in the world.
	Position [3]vec3
	// Normal is each corner's normal.
	Normal [3]vec3
	// UV is each corner's place in the lightmap.
	UV [3]vec2
	// Albedo is the color it sends back, from packUnorm.
	Albedo uint32
	// Emission is the light it gives off, from packShared.
	Emission uint32
	// Texel is the light sample it has to itself, or none.
	Texel uint32
}

// light kinds, as the shaders number them.
const (
	lightDistant = iota
	lightSphere
	lightRectangle
	lightPatch
)

// light is one light source as the shaders read it.
type light struct {
	// Position is the light's middle, or the way to a distant light.
	Position vec3
	// Kind is one of the light kinds.
	Kind uint32
	// Direction is what a panel or a cone shines toward.
	Direction vec3
	// Radius is a sphere's radius, or a distant light's angular one.
	Radius float32
	// Color is the light that arrives face on: at any distance from a distant
	// light, and at a distance of one unit from any other.
	Color vec3
	// Range is where the light ends, or zero.
	Range float32
	// AxisU is half a rectangle's width.
	AxisU vec3
	// CosInner is the cosine of the angle where a cone starts to fade.
	CosInner float32
	// AxisV is half a rectangle's height.
	AxisV vec3
	// CosOuter is the cosine of the angle where a cone ends, or -1.
	CosOuter float32
	// BounceOnly is one for a light the game draws live, whose own light the
	// lightmap leaves out while keeping what it bounces.
	BounceOnly uint32
	// FirstGlow is the first of a glowing patch's run of triangles.
	FirstGlow uint32
	// GlowCount is how many the run has.
	GlowCount uint32
}

// glow is one triangle of a glowing patch.
type glow struct {
	// Triangle is its place among the scene's triangles.
	Triangle uint32
	// Area is the patch's area up to its end.
	Area float32
}

// Scene is a map ready to light.
type Scene struct {
	// triangles are every surface that blocks or returns light; the first
	// lightmapped ones are the lightmap's own.
	triangles   []triangle
	lightmapped int
	// charts holds each lightmapped triangle's chart.
	charts []uint32
	// chartOf holds each atlas texel's chart, or none.
	chartOf []uint32
	// size is the lightmap's width.
	size int
	// lights are what shines, and glows the triangles of its patches.
	lights []light
	glows  []glow
	// sky is the even light from above.
	sky vec3
}

// surface is one scene instance's triangle before it is matched to the
// lightmap's.
type surface struct {
	position [3]vec3
	normal   [3]vec3
	material *Material
	tint     vec3
}

// Load reads the scene files in dir. size and tile are the lightmap's size
// and the size of the tiles its texel file is stored in.
func Load(dir string, size, tile int, materials Materials) (*Scene, error) {
	// Read the scene's description.
	text, err := os.ReadFile(filepath.Join(dir, "scene_info.kv3"))
	if err != nil {
		return nil, err
	}
	decoded, err := kv3.DecodeText(text)
	if err != nil {
		return nil, err
	}
	info, _ := decoded.(map[string]any)

	// Read the lights and what stands where.
	s := &Scene{size: size}
	s.readLights(info)
	surfaces, err := readSurfaces(dir, info, materials)
	if err != nil {
		return nil, err
	}

	// Read the lightmap's own triangles and give each its surface.
	if err := s.readAtlas(dir, tile); err != nil {
		return nil, err
	}
	s.match(surfaces)
	s.glowing()
	return s, nil
}

// readSurfaces returns every triangle of every instance that blocks light, in
// the world.
func readSurfaces(dir string, info map[string]any, materials Materials) ([]surface, error) {
	// Read the meshes.
	name, _ := info["mesh_file"].(string)
	data, err := os.ReadFile(filepath.Join(dir, filepath.Base(name)))
	if err != nil {
		return nil, err
	}
	decoded, err := kv3.Decode(data)
	if err != nil {
		return nil, errors.Wrap(err, name)
	}
	file, _ := decoded.(map[string]any)
	meshes := kv3.List(file["meshes"])

	// Place each instance.
	var out []surface
	for i, item := range kv3.List(info["instances"]) {
		instance, _ := item.(map[string]any)
		index := int(kv3.Number(instance["mesh"]))
		if index < 0 || index >= len(meshes) {
			return nil, errors.Errorf("instance %d names mesh %d of %d", i, index, len(meshes))
		}
		path, _ := instance["material"].(string)
		material := materials.Material(path)
		if material.Transparent {
			continue
		}
		mesh, _ := meshes[index].(map[string]any)
		placed, err := place(mesh, floats(instance["transform"]), material)
		if err != nil {
			return nil, errors.Wrapf(err, "mesh %d", index)
		}
		out = append(out, placed...)
	}
	return out, nil
}

// place returns a mesh's triangles, moved by a 3x4 transform when it has one.
func place(mesh map[string]any, transform []float32, material *Material) ([]surface, error) {
	// Find the vertex attributes.
	stride := int(kv3.Number(mesh["vertex_stride"]))
	normalAt, tintAt := -1, -1
	for _, item := range kv3.List(mesh["attributes"]) {
		attribute, _ := item.(map[string]any)
		offset := int(kv3.Number(attribute["offset"]))
		switch attribute["name"] {
		case "normal":
			normalAt = offset
		case "VertexPaintTintColor":
			tintAt = offset
		}
	}
	vertices, _ := mesh["vertices"].(kv3.Blob)
	indices, _ := mesh["indices"].(kv3.Blob)
	count := int(kv3.Number(mesh["vertex_count"]))
	if stride < 3 || len(vertices.Data) < count*stride*4 {
		return nil, errors.New("the vertices are cut short")
	}
	at := func(vertex, offset int) vec3 {
		var v vec3
		for k := range v {
			v[k] = math.Float32frombits(binary.LittleEndian.Uint32(vertices.Data[(vertex*stride+offset+k)*4:]))
		}
		return v
	}

	// Build each triangle.
	mirrored := len(transform) == 12 && determinant(transform) < 0
	out := make([]surface, 0, len(indices.Data)/12)
	for t := 0; t+12 <= len(indices.Data); t += 12 {
		one := surface{material: material, tint: vec3{1, 1, 1}}
		var tint vec3
		for k := range 3 {
			// Read the vertex, moved into the world.
			vertex := int(binary.LittleEndian.Uint32(indices.Data[t+k*4:]))
			if vertex >= count {
				return nil, errors.Errorf("index %d is past the %d vertices", vertex, count)
			}
			corner := k
			if mirrored {
				corner = 2 - k
			}
			one.position[corner] = move(transform, at(vertex, 0), 1)
			if normalAt >= 0 && normalAt+3 <= stride {
				one.normal[corner] = unit(move(transform, at(vertex, normalAt), 0))
			}
			if tintAt >= 0 && tintAt+3 <= stride {
				tint = add(tint, scale(at(vertex, tintAt), 1.0/3))
			}
		}
		if tintAt >= 0 {
			one.tint = tint
		}
		out = append(out, one)
	}
	return out, nil
}

// readAtlas reads the lightmap's triangles and which chart owns each texel.
func (s *Scene) readAtlas(dir string, tile int) error {
	// Read the geometry's header.
	data, err := os.ReadFile(filepath.Join(dir, "lightmap_packing_geometry.dat"))
	if err != nil {
		return err
	}
	word := func(at int) uint32 {
		if at < 0 || at+4 > len(data) {
			return 0
		}
		return binary.LittleEndian.Uint32(data[at:])
	}
	number := func(at int) float32 { return math.Float32frombits(word(at)) }

	// Find each part, which follows the one before.
	const headerSize, vertexSize = 12, 40
	uvs := headerSize + int(word(8))*vertexSize
	indexCount := uvs + int(word(8))*8
	indices := indexCount + 4
	charts := indices + int(word(indexCount))*4
	chartOf := charts + 4 + int(word(charts))*28
	s.lightmapped = int(word(indexCount)) / 3
	if word(4) != vertexSize || chartOf+s.lightmapped*4 > len(data) {
		return errors.New("lightmap_packing_geometry.dat has an unknown layout")
	}

	// Read each triangle.
	s.triangles = make([]triangle, s.lightmapped)
	s.charts = make([]uint32, s.lightmapped)
	for i := range s.triangles {
		t := &s.triangles[i]
		t.Texel = none
		s.charts[i] = word(chartOf + i*4)
		for k := range 3 {
			vertex := int(word(indices + (i*3+k)*4))
			for c := range 3 {
				t.Position[k][c] = number(headerSize + vertex*vertexSize + c*4)
				t.Normal[k][c] = number(headerSize + vertex*vertexSize + 12 + c*4)
			}
			t.UV[k] = vec2{number(uvs+vertex*8) * float32(s.size), number(uvs+vertex*8+4) * float32(s.size)}
		}
	}

	// Read the texels' charts, stored tile by tile.
	data, err = os.ReadFile(filepath.Join(dir, "lightmap_info.dat"))
	if err != nil {
		return err
	}
	if len(data) != s.size*s.size*4 || tile <= 0 || s.size%tile != 0 {
		return errors.Errorf("lightmap_info.dat holds %d bytes for a lightmap %d wide", len(data), s.size)
	}
	s.chartOf = make([]uint32, s.size*s.size)
	across := s.size / tile
	for i := range s.chartOf {
		n := i / (tile * tile)
		in := i % (tile * tile)
		x, y := n%across*tile+in%tile, n/across*tile+in/tile
		s.chartOf[y*s.size+x] = binary.LittleEndian.Uint32(data[i*4:])
	}
	return nil
}

// match gives each lightmapped triangle the color of the surface at its
// place, then adds every surface the lightmap leaves out.
func (s *Scene) match(surfaces []surface) {
	// Index the surfaces by their centers.
	const cell = 1
	type key [3]int32
	at := func(p vec3, nudge vec3) key {
		var k key
		for i := range k {
			k[i] = int32(math.Floor(float64((p[i] + nudge[i]) / cell)))
		}
		return k
	}
	index := make(map[key][]int32, len(surfaces))
	for i := range surfaces {
		k := at(centroid(surfaces[i].position), vec3{})
		index[k] = append(index[k], int32(i))
	}

	// Find each lightmapped triangle's surface, looking past a cell's edge.
	const near = 0.1
	used := make([]bool, len(surfaces))
	for i := range s.triangles {
		t := &s.triangles[i]
		c, n := centroid(t.Position), face(t.Position)
		best, distance := int32(-1), float32(near)
		seen := map[key]bool{}
		for corner := range 8 {
			nudge := vec3{near, near, near}
			for axis := range 3 {
				if corner>>axis&1 != 0 {
					nudge[axis] = -near
				}
			}
			k := at(c, nudge)
			if seen[k] {
				continue
			}
			seen[k] = true
			for _, j := range index[k] {
				d := length(sub(centroid(surfaces[j].position), c))
				if d < distance && abs(dot(face(surfaces[j].position), n)) > 0.9 {
					best, distance = j, d
				}
			}
		}
		t.Albedo = packUnorm(vec3{0.4, 0.4, 0.4})
		if best >= 0 {
			used[best] = true
			t.paint(&surfaces[best])
		}
		t.orient()
	}

	// Add the rest, each lit by one sample of its own.
	for i := range surfaces {
		if used[i] {
			continue
		}
		t := triangle{Position: surfaces[i].position, Normal: surfaces[i].normal}
		t.paint(&surfaces[i])
		t.orient()
		s.triangles = append(s.triangles, t)
	}
}

// paint gives a triangle a surface's color and glow.
func (t *triangle) paint(s *surface) {
	var albedo vec3
	for c := range albedo {
		albedo[c] = min(max(s.material.Albedo[c]*s.tint[c], 0), 0.9)
	}
	t.Albedo = packUnorm(albedo)
	t.Emission = packShared(s.material.Emission)
}

// orient winds a triangle so its face agrees with its normals, which say
// which side the player sees.
func (t *triangle) orient() {
	// Leave a triangle that already agrees.
	n := add(add(t.Normal[0], t.Normal[1]), t.Normal[2])
	if dot(face(t.Position), n) >= 0 {
		return
	}

	// Swap two of its corners.
	t.Position[1], t.Position[2] = t.Position[2], t.Position[1]
	t.Normal[1], t.Normal[2] = t.Normal[2], t.Normal[1]
	t.UV[1], t.UV[2] = t.UV[2], t.UV[1]
}

// floats returns a decoded list of numbers.
func floats(value any) []float32 {
	items := kv3.List(value)
	out := make([]float32, len(items))
	for i, item := range items {
		out[i] = float32(kv3.Number(item))
	}
	return out
}
