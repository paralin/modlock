package ui

import (
	"cmp"
	"strconv"
	"strings"

	uipb "github.com/paralin/modlock/src/wasm/ui"
)

// emptyStyle is the encoding of a style with nothing set.
var emptyStyle = &uipb.Style{}

// wireStyle encodes style, or returns nil when it sets nothing.
func wireStyle(style *Style) *uipb.Style {
	// No style encodes as none.
	if style == nil {
		return nil
	}

	// Encode every field, the overflow of each axis falling back to Overflow.
	w := &uipb.Style{
		Width:           length(style.Width),
		Height:          length(style.Height),
		Flow:            lookup(flows, style.Flow, uipb.Flow_FLOW_NONE),
		HorizontalAlign: align(style.HorizontalAlign),
		VerticalAlign:   align(style.VerticalAlign),
		Margin:          edges(style.Margin),
		Padding:         edges(style.Padding),
		Background:      color(style.Background),
		Color:           color(style.Color),
		FontSize:        style.FontSize,
		Bold:            style.Bold,
		TextAlign:       align(style.TextAlign),
		BorderRadius:    style.BorderRadius,
		Opacity:         copied(style.Opacity),
		Face:            lookup(faces, style.Face, uipb.Face_FACE_DEFAULT),
		Uppercase:       style.Uppercase,
		LetterSpacing:   style.LetterSpacing,
		Shadow:          style.Shadow,
		BorderWidth:     style.BorderWidth,
		BorderColor:     color(style.BorderColor),
		X:               length(style.X),
		Y:               length(style.Y),
		MinWidth:        length(style.MinWidth),
		MaxWidth:        length(style.MaxWidth),
		MinHeight:       length(style.MinHeight),
		MaxHeight:       length(style.MaxHeight),
		ZIndex:          style.ZIndex,
		OverflowX:       overflow(cmp.Or(style.OverflowX, style.Overflow)),
		OverflowY:       overflow(cmp.Or(style.OverflowY, style.Overflow)),
		Gradient:        gradient(style.Gradient),
		BoxShadow:       shadow(style.BoxShadow),
		TextShadow:      shadow(style.TextShadow),
		Tint:            color(style.Tint),
		Saturation:      copied(style.Saturation),
		Brightness:      copied(style.Brightness),
		Contrast:        copied(style.Contrast),
		Blur:            style.Blur,
		Italic:          style.Italic,
		Weight:          lookup(weights, style.Weight, uipb.Weight_WEIGHT_DEFAULT),
		LineHeight:      style.LineHeight,
		NoWrap:          style.NoWrap,
		TextOverflow:    lookup(textOverflows, style.TextOverflow, uipb.TextOverflow_TEXT_OVERFLOW_DEFAULT),
		Decoration:      lookup(decorations, style.Decoration, uipb.Decoration_DECORATION_NONE),
		Transform:       transform(style),
		Turn:            style.Turn,
		Clip:            clip(style.Clip),
		Transition:      transition(style.Transition),
	}

	// Drop a style that sets nothing.
	if w.EqualVT(emptyStyle) {
		return nil
	}
	return w
}

// copied returns a copy of an optional value, so the screen kept for the next
// diff holds none of the mod's pointers.
func copied(value *float32) *float32 {
	if value == nil {
		return nil
	}
	return new(*value)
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
	return &uipb.Gradient{Shape: lookup(shapes, value.Shape, uipb.GradientShape_GRADIENT_SHAPE_DOWN), Stops: stops}
}

// shadow encodes a shadow.
func shadow(value *Shadow) *uipb.Shadow {
	if value == nil {
		return nil
	}
	return &uipb.Shadow{
		X:      value.X,
		Y:      value.Y,
		Blur:   value.Blur,
		Spread: value.Spread,
		Color:  color(value.Color),
		Inset:  value.Inset,
	}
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

// transition encodes a transition.
func transition(value *Transition) *uipb.Transition {
	if value == nil {
		return nil
	}
	t := &uipb.Transition{Seconds: value.Seconds, Delay: value.Delay, Easing: easing(value.Easing)}
	if len(value.Curve) == 4 {
		t.Curve = &uipb.Curve{X1: value.Curve[0], Y1: value.Curve[1], X2: value.Curve[2], Y2: value.Curve[3]}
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

// clock encodes a label's clock.
func clock(value *Clock) *uipb.Clock {
	if value == nil {
		return nil
	}
	c := &uipb.Clock{Seconds: value.Seconds, Up: value.Up, Paused: value.Paused, Run: value.Run}
	switch value.Format {
	case ClockSeconds:
		c.Format = uipb.ClockFormat_CLOCK_FORMAT_SECONDS
	case ClockTenths:
		c.Format = uipb.ClockFormat_CLOCK_FORMAT_TENTHS
	}
	return c
}

// align encodes an alignment: left and top start, right and bottom end.
func align(value Align) uipb.Align {
	switch value {
	case Center:
		return uipb.Align_ALIGN_CENTER
	case Right, Bottom:
		return uipb.Align_ALIGN_END
	}
	return uipb.Align_ALIGN_START
}

// overflow encodes an overflow.
func overflow(value Overflow) uipb.Overflow {
	return lookup(overflows, value, uipb.Overflow_OVERFLOW_DEFAULT)
}

// easing encodes an easing, which is EaseOut unless set.
func easing(value Easing) uipb.Easing {
	switch value {
	case EaseIn:
		return uipb.Easing_EASING_EASE_IN
	case EaseInOut:
		return uipb.Easing_EASING_EASE_IN_OUT
	case Linear:
		return uipb.Easing_EASING_LINEAR
	}
	return uipb.Easing_EASING_EASE_OUT
}

// scaling encodes a way to fit a picture.
func scaling(value Scaling) uipb.Scaling {
	return lookup(scalings, value, uipb.Scaling_SCALING_DEFAULT)
}

// heroLook encodes a picture of a hero.
func heroLook(value HeroLook) uipb.HeroLook {
	return lookup(heroLooks, value, uipb.HeroLook_HERO_LOOK_SMALL)
}

// hudPart encodes a part of the game's HUD.
func hudPart(value HudPart) uipb.HudPart {
	return lookup(hudParts, value, uipb.HudPart_HUD_PART_UNKNOWN)
}

// The wire value of each option, by the option's name. Every option name is
// its wire name after the enum's prefix, in lower camel case: SemiBold is
// "semiBold" and encodes as WEIGHT_SEMI_BOLD.
var (
	// flows encodes each Flow.
	flows = optionNames[uipb.Flow](uipb.Flow_value, "FLOW_")
	// overflows encodes each Overflow.
	overflows = optionNames[uipb.Overflow](uipb.Overflow_value, "OVERFLOW_")
	// faces encodes each Face.
	faces = optionNames[uipb.Face](uipb.Face_value, "FACE_")
	// weights encodes each Weight.
	weights = optionNames[uipb.Weight](uipb.Weight_value, "WEIGHT_")
	// textOverflows encodes each TextOverflow.
	textOverflows = optionNames[uipb.TextOverflow](uipb.TextOverflow_value, "TEXT_OVERFLOW_")
	// decorations encodes each Decoration.
	decorations = optionNames[uipb.Decoration](uipb.Decoration_value, "DECORATION_")
	// shapes encodes each gradient Shape.
	shapes = optionNames[uipb.GradientShape](uipb.GradientShape_value, "GRADIENT_SHAPE_")
	// scalings encodes each Scaling.
	scalings = optionNames[uipb.Scaling](uipb.Scaling_value, "SCALING_")
	// heroLooks encodes each HeroLook.
	heroLooks = optionNames[uipb.HeroLook](uipb.HeroLook_value, "HERO_LOOK_")
	// hudParts encodes each HudPart.
	hudParts = optionNames[uipb.HudPart](uipb.HudPart_value, "HUD_PART_")
)

// optionNames maps the option name of each generated wire value named with
// prefix to that value: "HUD_PART_LEVEL_UP" becomes "levelUp".
func optionNames[T ~int32](wire map[string]int32, prefix string) map[string]T {
	names := make(map[string]T, len(wire))
	for wireName, value := range wire {
		// Skip a value outside the enum's prefix.
		rest, ok := strings.CutPrefix(wireName, prefix)
		if !ok {
			continue
		}

		// Join the words in lower camel case.
		var name strings.Builder
		for i, word := range strings.Split(strings.ToLower(rest), "_") {
			if i > 0 && word != "" {
				word = strings.ToUpper(word[:1]) + word[1:]
			}
			name.WriteString(word)
		}
		names[name.String()] = T(value)
	}
	return names
}

// lookup returns the wire value of option name, or fallback when names lacks
// it.
func lookup[N ~string, T any](names map[string]T, name N, fallback T) T {
	if value, ok := names[string(name)]; ok {
		return value
	}
	return fallback
}
