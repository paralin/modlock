package lightbake

import (
	"encoding/json"
	"math"
	"os"

	"github.com/paralin/modlock/source2/kv3"
	"github.com/pkg/errors"
)

// Rig is light a map's author adds for the bake alone. The game never sees
// these lights, so a map can have thousands of them at no cost to a frame.
type Rig struct {
	// Lights are the added lights.
	Lights []rigLight `json:"lights"`
	// Sky replaces the even light of the sky, when given.
	Sky *vec3 `json:"sky,omitempty"`
	// Reflections are the places the map's cube maps are drawn from, in the
	// order of its cube map and light probe entities, when given. Otherwise
	// the baker takes each light probe volume's.
	Reflections []vec3 `json:"reflections,omitempty"`
}

// rigLight is one added light.
type rigLight struct {
	// Kind is "sphere", "panel" or "sun". A sphere shines all around it, or
	// within Cone; a panel shines from its front; a sun shines from far away.
	Kind string `json:"kind"`
	// At is where the light's middle is. A sun has none.
	At vec3 `json:"at"`
	// Toward is the direction the light shines, for a panel, a cone or a sun.
	Toward vec3 `json:"toward"`
	// Color is the light's linear color.
	Color vec3 `json:"color"`
	// Power is how bright a white surface facing the light looks: at any
	// distance for a sun, and at 100 units for the others.
	Power float32 `json:"power"`
	// Radius is a sphere's radius, or half a sun's width in degrees. A wider
	// light casts softer shadows.
	Radius float32 `json:"radius"`
	// Size is a panel's width, which is level, and height.
	Size vec2 `json:"size"`
	// Cone is the angles from Toward, in degrees, where the light starts to
	// fade and where it ends. Zero is no cone.
	Cone vec2 `json:"cone"`
	// Range is where the light ends; zero lets it fade by itself.
	Range float32 `json:"range"`
	// Live is a light the map also has as an entity the game draws, so only
	// what it bounces is baked.
	Live bool `json:"live"`
}

// ReadRig reads a rig from a JSON file.
func ReadRig(path string) (*Rig, error) {
	// Decode the file, and name it in an error, which JSON's own does not.
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	rig := &Rig{}
	if err := json.Unmarshal(data, rig); err != nil {
		return nil, errors.Wrap(err, path)
	}
	return rig, nil
}

// Add adds a rig's lights to the scene.
func (s *Scene) Add(rig *Rig) error {
	if rig.Sky != nil {
		s.sky = *rig.Sky
	}
	for i := range rig.Lights {
		l, err := rig.Lights[i].light()
		if err != nil {
			return errors.Wrapf(err, "light %d", i)
		}
		s.lights = append(s.lights, l)
	}
	return nil
}

// light is the light as the shaders read it.
func (r *rigLight) light() (light, error) {
	// Turn the power at the measured distance into the light one unit away.
	const measured = 100
	strength := r.Power * math.Pi
	if r.Kind != "sun" {
		strength *= measured * measured
	}
	l := light{Position: r.At, Color: scale(r.Color, strength), Radius: r.Radius, Range: r.Range, CosInner: -1, CosOuter: -1}
	if r.Live {
		l.BounceOnly = 1
	}

	// Aim it.
	if r.Toward != (vec3{}) {
		l.Direction = unit(r.Toward)
	} else if r.Kind != "sphere" || r.Cone[1] > 0 {
		return l, errors.Errorf("a %s that shines nowhere: give toward", r.Kind)
	}
	if r.Cone[1] > 0 {
		cosine := func(degrees float32) float32 { return float32(math.Cos(float64(degrees) * math.Pi / 180)) }
		l.CosInner, l.CosOuter = cosine(r.Cone[0]), cosine(r.Cone[1])
	}

	// Shape it.
	switch r.Kind {
	case "sphere":
		l.Kind, l.Radius = lightSphere, max(r.Radius, 1)
	case "panel":
		side := cross(vec3{0, 0, 1}, l.Direction)
		if length(side) < 1e-3 {
			side = vec3{1, 0, 0}
		}
		side = unit(side)
		l.Kind, l.Radius = lightRectangle, 0
		l.AxisU, l.AxisV = scale(side, r.Size[0]/2), scale(cross(l.Direction, side), r.Size[1]/2)
	case "sun":
		l.Kind, l.Position = lightDistant, scale(l.Direction, -1)
		l.Radius = float32(math.Tan(float64(r.Radius) * math.Pi / 180))
	default:
		return l, errors.Errorf("no kind of light is called %q", r.Kind)
	}
	return l, nil
}

// readLights reads the sky and every light that shines.
func (s *Scene) readLights(info map[string]any) {
	// Read the sky's even light.
	ibl, _ := info["ibl"].(map[string]any)
	copy(s.sky[:], floats(ibl["uniform_sky_color"]))

	// Read each light. The compiler lists a light the game draws live twice:
	// once blacked out, and once without the baked flag.
	const baked, bounceOnly = 1, 8
	for _, item := range kv3.List(info["lights"]) {
		entry, _ := item.(map[string]any)
		barn, _ := entry["barn"].(map[string]any)
		var color vec3
		copy(color[:], floats(barn["m_vColor"]))
		position := floats(barn["m_vLightPosition"])
		flags := int(kv3.Number(entry["path_trace_light_flags"]))
		if color == (vec3{}) || len(position) != 4 || flags&baked == 0 {
			continue
		}

		// A color is the light a white surface facing it sends back, so the
		// light that arrives is pi times as strong.
		l := light{Position: vec3(position[:3]), Color: scale(color, math.Pi), CosInner: -1, CosOuter: -1}
		luminaire, _ := barn["m_Luminaire"].(map[string]any)
		tangents := kv3.List(luminaire["m_ScaledTangents"])
		if len(tangents) == 2 {
			copy(l.AxisU[:], floats(tangents[0]))
			copy(l.AxisV[:], floats(tangents[1]))
		}
		if flags&bounceOnly != 0 {
			l.BounceOnly = 1
		}
		if position[3] == 0 {
			l.Kind, l.Position, l.Radius = lightDistant, unit(l.Position), length(l.AxisU)
			s.lights = append(s.lights, l)
			continue
		}

		// A light with no surface still gets a small one, for soft shadows.
		const smallest = 4
		l.Kind, l.Radius = lightSphere, max(length(l.AxisU), smallest)
		if fade := floats(barn["m_vDistanceFade"]); len(fade) == 2 && fade[1] < 0 {
			l.Range = -fade[0] / fade[1]
		}
		s.lights = append(s.lights, l)
	}
}

// glowing groups the glowing triangles into patches, each a light of its own,
// so a sign or a lamp lights what is near it without any light beside it.
func (s *Scene) glowing() {
	// Sort the triangles into patches by their glow and place.
	const patch = 192
	type key struct {
		emission uint32
		cell     [3]int32
	}
	patches := map[key][]uint32{}
	var order []key
	for i := range s.triangles {
		t := &s.triangles[i]
		if t.Emission == 0 {
			continue
		}
		c := center(t.Position)
		k := key{emission: t.Emission}
		for a := range c {
			k.cell[a] = int32(math.Floor(float64(c[a] / patch)))
		}
		if patches[k] == nil {
			order = append(order, k)
		}
		patches[k] = append(patches[k], uint32(i))
	}

	// Make each patch a light.
	const least = 0.002
	for _, k := range order {
		l := light{Kind: lightPatch, Color: unpackShared(k.emission), FirstGlow: uint32(len(s.glows)), CosInner: -1, CosOuter: -1}
		area := float32(0)
		var center vec3
		for _, i := range patches[k] {
			p := s.triangles[i].Position
			size := length(cross(sub(p[1], p[0]), sub(p[2], p[0]))) / 2
			center = add(center, scale(add(add(p[0], p[1]), p[2]), size/3))
			area += size
			s.glows = append(s.glows, glow{Triangle: i, Area: area})
		}
		l.GlowCount = uint32(len(patches[k]))
		bright := max(l.Color[0], l.Color[1], l.Color[2])
		if area <= 0 || bright*area < 1 {
			s.glows = s.glows[:l.FirstGlow]
			continue
		}
		l.Position = scale(center, 1/area)
		l.Range = float32(math.Sqrt(float64(bright * area / 2 / least)))
		s.lights = append(s.lights, l)
	}
}

// grid is the lights that reach each cell of the space.
type grid struct {
	// origin is the low corner of the space.
	origin vec3
	// cell is the width of a cell.
	cell float32
	// size is how many cells there are along each axis.
	size [3]uint32
	// first holds each cell's first item, then one past the last.
	first []uint32
	// items holds the lights of each cell, by their place in the scene.
	items []uint32
}

// lightGrid sorts the lights into cells. A light reaches as far as its range,
// or as far as it gives any light worth tracing.
func (s *Scene) lightGrid() *grid {
	// Bound the space.
	low, high := vec3{math.MaxFloat32, math.MaxFloat32, math.MaxFloat32}, vec3{-math.MaxFloat32, -math.MaxFloat32, -math.MaxFloat32}
	for i := range s.triangles {
		for _, p := range s.triangles[i].Position {
			for a := range 3 {
				low[a], high[a] = min(low[a], p[a]), max(high[a], p[a])
			}
		}
	}
	g := &grid{origin: low, cell: 256}
	for cells := math.MaxInt; cells > 1<<18; {
		g.cell *= 1.25
		cells = 1
		for a := range 3 {
			g.size[a] = uint32((high[a]-low[a])/g.cell) + 1
			cells *= int(g.size[a])
		}
	}

	// Find the cells each light reaches.
	const least = 0.002
	lists := make([][]uint32, int(g.size[0]*g.size[1]*g.size[2]))
	for n := range s.lights {
		l := &s.lights[n]
		var from, to [3]uint32
		reach := float32(math.MaxFloat32)
		if l.Kind != lightDistant {
			reach = float32(math.Sqrt(float64(max(l.Color[0], l.Color[1], l.Color[2]) / least)))
			if l.Range > 0 {
				reach = min(reach, l.Range)
			}
		}
		for a := range 3 {
			clamp := func(v float32) uint32 {
				return uint32(min(max((v-g.origin[a])/g.cell, 0), float32(g.size[a]-1)))
			}
			from[a], to[a] = clamp(l.Position[a]-reach), clamp(l.Position[a]+reach)
			if l.Kind == lightDistant {
				from[a], to[a] = 0, g.size[a]-1
			}
		}
		for z := from[2]; z <= to[2]; z++ {
			for y := from[1]; y <= to[1]; y++ {
				for x := from[0]; x <= to[0]; x++ {
					i := (z*g.size[1]+y)*g.size[0] + x
					lists[i] = append(lists[i], uint32(n))
				}
			}
		}
	}

	// Lay the lists end to end.
	for _, list := range lists {
		g.first = append(g.first, uint32(len(g.items)))
		g.items = append(g.items, list...)
	}
	g.first = append(g.first, uint32(len(g.items)))
	return g
}
