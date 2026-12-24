package physics

import (
	"encoding/binary"
	"math"

	"github.com/paralin/modlock/source2/kv3"
)

const (
	// capRings is how many bands of latitude a sphere has from pole to pole.
	capRings = 8
	// capSegments is how many segments a sphere has around its axis.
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

// builder collects one shape, placing its points by the pose. A geometry it
// cannot read adds no triangles.
type builder struct {
	// shape is the shape so far.
	shape Shape
	// pose is a 3 by 4 matrix, row by row, or nil to leave points in place.
	pose []float64
}

// point adds a point, placed by the pose.
func (b *builder) point(p Vec3) {
	if r := b.pose; r != nil {
		p = Vec3{
			r[0]*p[0] + r[1]*p[1] + r[2]*p[2] + r[3],
			r[4]*p[0] + r[5]*p[1] + r[6]*p[2] + r[7],
			r[8]*p[0] + r[9]*p[1] + r[10]*p[2] + r[11],
		}
	}
	b.shape.Points = append(b.shape.Points, p)
}

// points adds the points of a blob of three little-endian floats each.
func (b *builder) points(value any) {
	data := blob(value)
	b.shape.Points = make([]Vec3, 0, len(data)/12)
	for ; len(data) >= 12; data = data[12:] {
		var p Vec3
		for i := range p {
			p[i] = float64(math.Float32frombits(binary.LittleEndian.Uint32(data[i*4:])))
		}
		b.point(p)
	}
}

// sphere tessellates a sphere, a capsule whose centers meet.
func (b *builder) sphere(stored map[string]any) {
	center := readVec3(stored["m_vCenter"])
	b.tessellate(center, center, kv3.Number(stored["m_flRadius"]))
}

// capsule tessellates a capsule between its two centers.
func (b *builder) capsule(stored map[string]any) {
	if centers := kv3.List(stored["m_vCenter"]); len(centers) == 2 {
		b.tessellate(readVec3(centers[0]), readVec3(centers[1]), kv3.Number(stored["m_flRadius"]))
	}
}

// tessellate adds a capsule as rings of latitude: the lower half around c0 and
// the upper around c1.
func (b *builder) tessellate(c0, c1 Vec3, radius float64) {
	// Build a frame around the axis.
	b.shape.Solid = true
	axis := c1.Sub(c0)
	if axis.Length() < 1e-6 {
		axis = Vec3{0, 0, 1}
	}
	axis = axis.Scale(1 / axis.Length())

	// Cross it with a side it is not close to.
	side := Vec3{1, 0, 0}
	if math.Abs(axis[0]) > 0.9 {
		side = Vec3{0, 1, 0}
	}
	u := axis.Cross(side)
	u = u.Scale(1 / u.Length())
	v := axis.Cross(u)

	// Add each ring; the equator appears once per half.
	for half, center := range [2]Vec3{c0, c1} {
		for ring := range capRings/2 + 1 {
			lat := math.Pi * (float64(ring+half*capRings/2)/capRings - 0.5)
			for segment := range capSegments {
				lon := 2 * math.Pi * float64(segment) / capSegments
				dir := u.Scale(math.Cos(lat) * math.Cos(lon)).Add(v.Scale(math.Cos(lat) * math.Sin(lon))).Add(axis.Scale(math.Sin(lat)))
				b.point(center.Add(dir.Scale(radius)))
			}
		}
	}

	// Join each ring to the next.
	for ring := range uint32(capRings + 1) {
		for segment := range uint32(capSegments) {
			a, n := ring*capSegments+segment, ring*capSegments+(segment+1)%capSegments
			b.shape.Triangles = append(b.shape.Triangles, [3]uint32{a, n, n + capSegments}, [3]uint32{a, n + capSegments, a + capSegments})
		}
	}
}

// hull triangulates a convex hull, fanning each face around the loop of
// half-edges that bounds it. Each edge is 4 bytes: the next edge around its
// face, its twin, its origin vertex and its face.
func (b *builder) hull(stored map[string]any) {
	b.shape.Solid = true
	b.points(stored["m_VertexPositions"])
	edges := blob(stored["m_Edges"])
	for _, start := range blob(stored["m_Faces"]) {
		// Walk the face's loop, at most once around every edge.
		var loop []uint32
		edge := int(start)
		for range len(edges) / 4 {
			if edge*4+4 > len(edges) || int(edges[edge*4+2]) >= len(b.shape.Points) {
				break
			}
			loop = append(loop, uint32(edges[edge*4+2]))
			if edge = int(edges[edge*4]); edge == int(start) {
				break
			}
		}

		// Fan it from its first vertex.
		for i := 2; i < len(loop); i++ {
			b.shape.Triangles = append(b.shape.Triangles, [3]uint32{loop[0], loop[i-1], loop[i]})
		}
	}
}

// mesh reads a triangle mesh: vertices as three floats and triangles as
// three 32-bit vertex indices. A triangle that names a missing vertex is left
// out.
func (b *builder) mesh(stored map[string]any) {
	b.points(stored["m_Vertices"])
	for data := blob(stored["m_Triangles"]); len(data) >= 12; data = data[12:] {
		var t [3]uint32
		for i := range t {
			t[i] = binary.LittleEndian.Uint32(data[i*4:])
		}
		if int(max(t[0], t[1], t[2])) < len(b.shape.Points) {
			b.shape.Triangles = append(b.shape.Triangles, t)
		}
	}
}

// readVec3 returns a decoded KeyValues3 vector.
func readVec3(value any) Vec3 {
	var out Vec3
	copy(out[:], numbers(value))
	return out
}

// blob returns a decoded blob's bytes, or nil.
func blob(value any) []byte {
	b, _ := value.(kv3.Blob)
	return b.Data
}
