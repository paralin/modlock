package physics

import (
	"encoding/binary"
	"math"

	"github.com/paralin/modlock/source2/kv3"
)

// Vec3 is a point or direction in model space.
type Vec3 [3]float64

// Add returns a + b.
func (a Vec3) Add(b Vec3) Vec3 { return Vec3{a[0] + b[0], a[1] + b[1], a[2] + b[2]} }

// Sub returns a - b.
func (a Vec3) Sub(b Vec3) Vec3 { return Vec3{a[0] - b[0], a[1] - b[1], a[2] - b[2]} }

// Scale returns a times s.
func (a Vec3) Scale(s float64) Vec3 { return Vec3{a[0] * s, a[1] * s, a[2] * s} }

// Dot returns a · b.
func (a Vec3) Dot(b Vec3) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }

// Length returns a's length.
func (a Vec3) Length() float64 { return math.Sqrt(a.Dot(a)) }

// Cross returns a × b.
func (a Vec3) Cross(b Vec3) Vec3 {
	return Vec3{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}

// readPoints reads points stored as three little-endian floats each.
func readPoints(data []byte) []Vec3 {
	out := make([]Vec3, len(data)/12)
	for i := range out {
		for k := range 3 {
			out[i][k] = float64(math.Float32frombits(binary.LittleEndian.Uint32(data[i*12+k*4:])))
		}
	}
	return out
}

// readVec3 returns a decoded KeyValues3 vector.
func readVec3(value any) Vec3 {
	var out Vec3
	copy(out[:], numbers(value))
	return out
}

// numbers returns a decoded KeyValues3 list of numbers.
func numbers(value any) []float64 {
	var out []float64
	for _, item := range kv3.List(value) {
		out = append(out, kv3.Number(item))
	}
	return out
}
