package physics

import (
	"encoding/binary"
	"math"

	"github.com/paralin/modlock/source2/kv3"
)

// Tessellation of spheres and capsules: rings from pole to pole and segments
// around the axis.
const (
	capRings    = 8
	capSegments = 12
)

// Shape is one collision shape as triangles.
type Shape struct {
	// Attribute indexes Physics.Attributes, or is -1 when the shape names none.
	Attribute int
	// Solid is true for a closed convex volume, a sphere, capsule or hull, and
	// false for a triangle mesh, which may be open, such as terrain.
	Solid bool
	// Points are the shape's points, placed by its part's bind pose.
	Points []Vec3
	// Triangles are three indices into Points each.
	Triangles [][3]uint32
}

// builder collects one shape, placing its points by the pose.
type builder struct {
	// shape is the shape so far.
	shape Shape
	// pose is the part's bind pose, three rows of four, or nil.
	pose []float64
}

// point adds a point, placed by the pose, and returns its index.
func (b *builder) point(p Vec3) uint32 {
	if r := b.pose; r != nil {
		p = Vec3{
			r[0]*p[0] + r[1]*p[1] + r[2]*p[2] + r[3],
			r[4]*p[0] + r[5]*p[1] + r[6]*p[2] + r[7],
			r[8]*p[0] + r[9]*p[1] + r[10]*p[2] + r[11],
		}
	}
	b.shape.Points = append(b.shape.Points, p)
	return uint32(len(b.shape.Points) - 1)
}

// sphere reads a sphere's center and radius.
func sphere(attr int, pose []float64, s map[string]any) *Shape {
	center := readVec3(s["m_vCenter"])
	return tessellate(attr, pose, center, center, kv3.Number(s["m_flRadius"]))
}

// capsule reads a capsule's two centers and radius.
func capsule(attr int, pose []float64, c map[string]any) *Shape {
	centers := kv3.List(c["m_vCenter"])
	if len(centers) != 2 {
		return &Shape{}
	}
	return tessellate(attr, pose, readVec3(centers[0]), readVec3(centers[1]), kv3.Number(c["m_flRadius"]))
}

// tessellate builds a capsule between two centers, or a sphere when they
// meet, as rings of latitude: the lower half around c0 and the upper around
// c1.
func tessellate(attr int, pose []float64, c0, c1 Vec3, radius float64) *Shape {
	// The axis runs between the centers, or up when they meet.
	b := &builder{shape: Shape{Attribute: attr, Solid: true}, pose: pose}
	axis := c1.Sub(c0)
	if axis.Length() < 1e-6 {
		axis = Vec3{0, 0, 1}
	}
	axis = axis.Scale(1 / axis.Length())

	// Build a frame around it.
	side := Vec3{1, 0, 0}
	if math.Abs(axis[0]) > 0.9 {
		side = Vec3{0, 1, 0}
	}
	u := axis.Cross(side)
	u = u.Scale(1 / u.Length())
	v := axis.Cross(u)

	// Add each ring; the equator appears once per half.
	rings := 0
	for half, center := range [2]Vec3{c0, c1} {
		for i := half * capRings / 2; i <= capRings/2+half*capRings/2; i++ {
			lat := math.Pi * (float64(i)/capRings - 0.5)
			for j := range capSegments {
				lon := 2 * math.Pi * float64(j) / capSegments
				dir := u.Scale(math.Cos(lat) * math.Cos(lon)).Add(v.Scale(math.Cos(lat) * math.Sin(lon))).Add(axis.Scale(math.Sin(lat)))
				b.point(center.Add(dir.Scale(radius)))
			}
			rings++
		}
	}

	// Join each ring to the next.
	for ring := range rings - 1 {
		for j := range capSegments {
			a := uint32(ring*capSegments + j)
			n := uint32(ring*capSegments + (j+1)%capSegments)
			b.shape.Triangles = append(b.shape.Triangles,
				[3]uint32{a, n, n + capSegments},
				[3]uint32{a, n + capSegments, a + capSegments})
		}
	}
	return &b.shape
}

// hull triangulates a convex hull, fanning each face around the loop of
// half-edges that bounds it. Each edge is 4 bytes: the next edge around its
// face, its twin, its origin vertex and its face.
func hull(attr int, pose []float64, h map[string]any) *Shape {
	// Place the hull's points.
	b := &builder{shape: Shape{Attribute: attr, Solid: true}, pose: pose}
	positions, edges, faces := blob(h["m_VertexPositions"]), blob(h["m_Edges"]), blob(h["m_Faces"])
	if len(positions) == 0 || len(edges) == 0 || len(faces) == 0 {
		return &b.shape
	}
	points := readPoints(positions)
	for _, p := range points {
		b.point(p)
	}

	// Triangulate each face, which names the edge its loop starts from.
	for _, start := range faces {
		// Walk the loop, at most once around every edge.
		var loop []uint32
		for e, n := int(start), 0; n < len(edges)/4; n++ {
			if e*4+3 >= len(edges) || int(edges[e*4+2]) >= len(points) {
				break
			}
			loop = append(loop, uint32(edges[e*4+2]))
			if e = int(edges[e*4]); e == int(start) {
				break
			}
		}

		// Fan it from its first point.
		for i := 2; i < len(loop); i++ {
			b.shape.Triangles = append(b.shape.Triangles, [3]uint32{loop[0], loop[i-1], loop[i]})
		}
	}
	return &b.shape
}

// mesh reads a triangle mesh: vertices as three floats and triangles as
// three 32-bit vertex indices.
func mesh(attr int, pose []float64, m map[string]any) *Shape {
	// Place the mesh's points.
	b := &builder{shape: Shape{Attribute: attr}, pose: pose}
	points, triangles := readPoints(blob(m["m_Vertices"])), blob(m["m_Triangles"])
	count := uint32(len(points))
	for _, p := range points {
		b.point(p)
	}

	// Keep the triangles whose points it has.
	for i := 0; i+12 <= len(triangles); i += 12 {
		t := [3]uint32{
			binary.LittleEndian.Uint32(triangles[i:]),
			binary.LittleEndian.Uint32(triangles[i+4:]),
			binary.LittleEndian.Uint32(triangles[i+8:]),
		}
		if t[0] < count && t[1] < count && t[2] < count {
			b.shape.Triangles = append(b.shape.Triangles, t)
		}
	}
	return &b.shape
}

// blob returns a decoded blob's bytes, or nil.
func blob(value any) []byte {
	b, _ := value.(kv3.Blob)
	return b.Data
}
