package ui

import (
	"strconv"
	"strings"

	"github.com/paralin/modlock/mod"
	uipb "github.com/paralin/modlock/src/wasm/ui"
)

// emptyStyle is the encoding of a style with nothing set.
var emptyStyle = &uipb.Style{}

// Edges are distances in pixels: one for every side, [vertical, horizontal],
// or [top, right, bottom, left]. Nil is unset.
type Edges []float32

// pick returns over when it is set, and else base.
func pick[T comparable](over, base T) T {
	var zero T
	if over != zero {
		return over
	}
	return base
}

// pickList returns over when it is set, and else base.
func pickList[T any](over, base []T) []T {
	if over != nil {
		return over
	}
	return base
}

// copied returns a copy of an optional value, so the screen kept for the next
// diff holds none of the mod's pointers.
func copied[T any](value *T) *T {
	if value == nil {
		return nil
	}
	return new(*value)
}

// optional returns a pointer to value, or nil when it is empty.
func optional(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

// each encodes every one of values.
func each[T, W any](values []T, encode func(*T) *W) []*W {
	encoded := make([]*W, len(values))
	for i := range values {
		encoded[i] = encode(&values[i])
	}
	return encoded
}

// itemID returns the game's id of the item or ability called name, or 0 for
// none.
func itemID(name string) uint32 {
	if name == "" {
		return 0
	}
	return mod.ItemID(name)
}

// abilityTip encodes an ability's window as its id and whose hero it reads.
func abilityTip(value *AbilityTip) (id, player uint32) {
	if value == nil || value.Name == "" {
		return 0, 0
	}
	return itemID(value.Name), uint32(value.Player.Slot())
}

// classes splits an element's class into its names, or nil for none.
func classes(names string) []string {
	if strings.TrimSpace(names) == "" {
		return nil
	}
	return strings.Fields(names)
}

// length encodes a length, or nil when it is unset.
func length(value Length) *uipb.Length {
	switch value.kind {
	case pixelLength:
		return &uipb.Length{Value: &uipb.Length_Pixels{Pixels: value.value}}
	case percentLength:
		return &uipb.Length{Value: &uipb.Length_Percent{Percent: value.value}}
	case fitLength:
		return &uipb.Length{Value: &uipb.Length_FitChildren{FitChildren: true}}
	case fillLength:
		return &uipb.Length{Value: &uipb.Length_Fill{Fill: 1}}
	}
	return nil
}

// edges encodes edges: one for every side, [vertical, horizontal], or [top,
// right, bottom, left].
func edges(value Edges) *uipb.Edges {
	switch len(value) {
	case 0:
		return nil
	case 1:
		return &uipb.Edges{Top: value[0], Right: value[0], Bottom: value[0], Left: value[0]}
	case 2:
		return &uipb.Edges{Top: value[0], Right: value[1], Bottom: value[0], Left: value[1]}
	case 3:
		return &uipb.Edges{Top: value[0], Right: value[1], Bottom: value[2]}
	}
	return &uipb.Edges{Top: value[0], Right: value[1], Bottom: value[2], Left: value[3]}
}

const (
	// rgbDigits is the length of a color's hex digits without alpha.
	rgbDigits = 6
	// rgbaDigits is the length of a color's hex digits with alpha.
	rgbaDigits = 8
	// opaqueAlpha is the alpha byte of a color written without one.
	opaqueAlpha = 0xff
)

// color encodes "#rrggbb" or "#rrggbbaa" as 0xRRGGBBAA, or 0 when it is not a
// color.
func color(value string) uint32 {
	// Read the hex digits after an optional "#".
	value = strings.TrimPrefix(value, "#")
	if len(value) != rgbDigits && len(value) != rgbaDigits {
		return 0
	}
	rgba, err := strconv.ParseUint(value, 16, 32)
	if err != nil {
		return 0
	}

	// A color without alpha is opaque.
	if len(value) == rgbDigits {
		return uint32(rgba)<<8 | opaqueAlpha
	}
	return uint32(rgba)
}

// gradient encodes a gradient, spacing colors without places evenly.
func gradient(value *Gradient) *uipb.Gradient {
	// No gradient encodes as none.
	if value == nil {
		return nil
	}

	// Each color sits at its place, or evenly along the gradient.
	last := float32(max(1, len(value.Colors)-1))
	stops := make([]*uipb.GradientStop, len(value.Colors))
	for i, each := range value.Colors {
		at := float32(i) / last
		if i < len(value.At) {
			at = value.At[i]
		}
		stops[i] = &uipb.GradientStop{At: at, Color: color(each)}
	}
	return &uipb.Gradient{Shape: gradientShapes[value.Shape], Stops: stops}
}

// transform encodes a style's move, scale, turn and origin, or nil for none.
func transform(style *Style) *uipb.Transform {
	// A style that moves, scales, turns or sets an origin has a transform.
	if style.Translate == nil && style.Scale == nil && style.Rotate == 0 && style.Origin == nil {
		return nil
	}
	t := &uipb.Transform{Rotate: style.Rotate}
	if len(style.Translate) != 0 {
		t.TranslateX = style.Translate[0]
	}
	if len(style.Translate) > 1 {
		t.TranslateY = style.Translate[1]
	}

	// One scale factor scales both ways. The encoding copies each value, so
	// the screen kept for the next diff holds none of the mod's slices.
	switch len(style.Scale) {
	case 1:
		t.ScaleX, t.ScaleY = new(style.Scale[0]), new(style.Scale[0])
	case 2:
		t.ScaleX, t.ScaleY = new(style.Scale[0]), new(style.Scale[1])
	}
	if len(style.Origin) != 0 {
		t.OriginX = new(style.Origin[0])
	}
	if len(style.Origin) > 1 {
		t.OriginY = new(style.Origin[1])
	}
	return t
}

// clip encodes a clip: a box when Rect is set, otherwise a slice.
func clip(value *Clipping) *uipb.Clip {
	// No clip encodes as none, and a full Rect as a box.
	if value == nil {
		return nil
	}
	if len(value.Rect) == 4 {
		return &uipb.Clip{Shape: &uipb.Clip_Rect{Rect: &uipb.ClipRect{
			Top: value.Rect[0], Right: value.Rect[1], Bottom: value.Rect[2], Left: value.Rect[3],
		}}}
	}

	// Otherwise the clip is a slice about its center.
	slice := &uipb.ClipRadial{Start: value.Start, Sweep: value.Sweep}
	if len(value.Center) == 2 {
		slice.CenterX, slice.CenterY = new(value.Center[0]), new(value.Center[1])
	}
	return &uipb.Clip{Shape: &uipb.Clip_Radial{Radial: slice}}
}

// curve encodes a cubic Bezier curve's two control points, or nil unless value
// holds both.
func curve(value []float32) *uipb.Curve {
	if len(value) != 4 {
		return nil
	}
	return &uipb.Curve{X1: value[0], Y1: value[1], X2: value[2], Y2: value[3]}
}
