// Package entity reads the values of one of a map's entities: numbers,
// vectors, colors and placement, which a map keeps decoded or as text.
package entity

import (
	"math"
	"strings"

	"github.com/paralin/modlock/source2/entitylump"
	"github.com/paralin/modlock/source2/kv3"
)

// Values are an entity's values by name, as entitylump.Walk decodes them.
type Values map[string]any

// Class returns the entity's class.
func (v Values) Class() string { return v.Text("classname") }

// Text returns a value as text, or empty for any other kind.
func (v Values) Text(key string) string {
	text, _ := v[key].(string)
	return text
}

// Number returns a value as a number, or fallback when it is missing.
func (v Values) Number(key string, fallback float64) float64 {
	if v[key] == nil {
		return fallback
	}
	return entitylump.Number(v[key])
}

// Float returns a value as Number does, in a message's precision.
func (v Values) Float(key string, fallback float64) float32 {
	return float32(v.Number(key, fallback))
}

// Counts returns the values of the keys as whole numbers.
func (v Values) Counts(keys ...string) []uint32 {
	out := make([]uint32, len(keys))
	for i, key := range keys {
		out[i] = uint32(max(v.Number(key, 0), 0))
	}
	return out
}

// Vector returns the numbers of a value: a decoded list, or text of numbers
// with spaces between.
func (v Values) Vector(key string) []float32 {
	// Read text.
	if text, ok := v[key].(string); ok {
		fields := strings.Fields(text)
		out := make([]float32, len(fields))
		for i, field := range fields {
			out[i] = float32(entitylump.Number(field))
		}
		return out
	}

	// Read a decoded list.
	items := kv3.List(v[key])
	out := make([]float32, len(items))
	for i, item := range items {
		out[i] = float32(entitylump.Number(item))
	}
	return out
}

// Color returns an sRGB color of bytes as fractions, or nil for white and for
// an entity without one.
func (v Values) Color(key string) []float32 {
	color := v.Vector(key)
	if len(color) < 3 || color[0] == 255 && color[1] == 255 && color[2] == 255 {
		return nil
	}
	return []float32{color[0] / 255, color[1] / 255, color[2] / 255}
}

// Light returns an sRGB color of bytes as linear light times scale, and white
// for an entity without one.
func (v Values) Light(key string, scale float64) []float32 {
	color := v.Vector(key)
	out := []float32{float32(scale), float32(scale), float32(scale)}
	for i := range min(len(color), 3) {
		out[i] = float32(linear(float64(color[i])/255) * scale)
	}
	return out
}

// linear converts an sRGB component to linear light.
func linear(c float64) float64 {
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

// StartsDisabled reports whether the entity waits for the game to turn it on.
func (v Values) StartsDisabled() bool {
	return v.Number("StartDisabled", 0) != 0 || v["StartDisabled"] == "true"
}

// Forward returns the unit forward axis of the entity's pitch and yaw, in
// Source degrees.
func (v Values) Forward() []float32 {
	// An entity without both angles faces along x.
	angles := v.Vector("angles")
	if len(angles) < 2 {
		return []float32{1, 0, 0}
	}

	// Turn by them.
	pitch := float64(angles[0]) * math.Pi / 180
	yaw := float64(angles[1]) * math.Pi / 180
	return []float32{
		float32(math.Cos(pitch) * math.Cos(yaw)),
		float32(math.Cos(pitch) * math.Sin(yaw)),
		float32(-math.Sin(pitch)),
	}
}

// Transform returns the entity's 3x4 row-major transform into the world, from
// its origin, Source angles and scales, times scale.
func (v Values) Transform(scale float64) []float32 {
	// Read the scales, where a missing or zero one leaves the size alone.
	scales := [3]float64{scale, scale, scale}
	for i, s := range v.Vector("scales") {
		if i < 3 && s != 0 {
			scales[i] *= float64(s)
		}
	}

	// Turn by yaw, then pitch, then roll.
	sin, cos := [3]float64{}, [3]float64{1, 1, 1}
	for i, angle := range v.Vector("angles") {
		if i < 3 {
			sin[i], cos[i] = math.Sincos(float64(angle) * math.Pi / 180)
		}
	}
	sp, sy, sr, cp, cy, cr := sin[0], sin[1], sin[2], cos[0], cos[1], cos[2]
	turn := [3][3]float64{
		{cp * cy, sr*sp*cy - cr*sy, cr*sp*cy + sr*sy},
		{cp * sy, sr*sp*sy + cr*cy, cr*sp*sy - sr*cy},
		{-sp, sr * cp, cr * cp},
	}

	// Scale the axes and move to the origin.
	origin := v.Vector("origin")
	var out []float32
	for row := range 3 {
		for axis := range 3 {
			out = append(out, float32(turn[row][axis]*scales[axis]))
		}
		at := float32(0)
		if row < len(origin) {
			at = origin[row]
		}
		out = append(out, at)
	}
	return out
}
