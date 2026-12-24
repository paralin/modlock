package studio

import (
	"math"
	"strings"

	"github.com/paralin/modlock/source2/entitylump"
	"github.com/paralin/modlock/source2/kv3"
)

// entity is one entity's values by key. A map's compiler writes a number as a
// number or as text, so its readers take both.
type entity map[string]any

// text returns a value as text, or empty for any other kind.
func (e entity) text(key string) string { return asString(e[key]) }

// number returns a value as a number, or zero when it is missing.
func (e entity) number(key string) float64 { return entitylump.Number(e[key]) }

// numberOr returns a value as a number, or fallback when it is missing.
func (e entity) numberOr(key string, fallback float64) float64 {
	if e[key] == nil {
		return fallback
	}
	return e.number(key)
}

// float returns numberOr for a message's field.
func (e entity) float(key string, fallback float64) float32 {
	return float32(e.numberOr(key, fallback))
}

// vector returns a value's numbers, from a list or from text with spaces
// between them.
func (e entity) vector(key string) []float32 {
	// Split text into a list.
	items := kv3.List(e[key])
	if text, ok := e[key].(string); ok {
		for _, field := range strings.Fields(text) {
			items = append(items, field)
		}
	}

	// Read each item as a number.
	out := make([]float32, len(items))
	for i, item := range items {
		out[i] = float32(entitylump.Number(item))
	}
	return out
}

// box returns the entity's corners, and false for one without a box.
func (e entity) box() (mins, maxs []float32, ok bool) {
	mins, maxs = e.vector("box_mins"), e.vector("box_maxs")
	return mins, maxs, len(mins) == 3 && len(maxs) == 3
}

// startsDisabled reports whether an entity waits for the game to turn it on.
func (e entity) startsDisabled() bool {
	return e.number("StartDisabled") != 0 || e["StartDisabled"] == "true"
}

// transform returns the entity's 3x4 row-major transform into the world,
// from its origin, Source angles and scales, times scale.
func (e entity) transform(scale float64) []float32 {
	// Read the scales, where a missing or zero one leaves the size alone.
	scales := [3]float64{scale, scale, scale}
	for i, v := range e.vector("scales") {
		if i < 3 && v != 0 {
			scales[i] *= float64(v)
		}
	}

	// Turn by yaw, then pitch, then roll.
	var sin [3]float64
	cos := [3]float64{1, 1, 1}
	for i, angle := range e.vector("angles") {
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
	origin := e.vector("origin")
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

// color returns an sRGB color of bytes as fractions, or nil for white and for
// an entity without one.
func (e entity) color(key string) []float32 {
	color := e.vector(key)
	if len(color) < 3 || color[0] == 255 && color[1] == 255 && color[2] == 255 {
		return nil
	}
	return []float32{color[0] / 255, color[1] / 255, color[2] / 255}
}

// linearColor returns an sRGB color of bytes as linear light times scale, and
// white for an entity without one.
func (e entity) linearColor(key string, scale float64) []float32 {
	color := e.vector(key)
	out := []float32{float32(scale), float32(scale), float32(scale)}
	for i := range min(len(color), 3) {
		out[i] = float32(linear(float64(color[i])/255) * scale)
	}
	return out
}

// counts returns the values of the keys as whole numbers.
func (e entity) counts(keys ...string) []uint32 {
	out := make([]uint32, len(keys))
	for i, key := range keys {
		out[i] = uint32(max(e.number(key), 0))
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
