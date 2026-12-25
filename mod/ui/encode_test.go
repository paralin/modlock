package ui

import (
	"reflect"
	"testing"

	uipb "github.com/paralin/modlock/src/wasm/ui"
)

// TestWireStyleEncodesEveryField sends something for each field a style sets,
// so a field added to Style is not dropped, and nothing for an empty style.
func TestWireStyleEncodesEveryField(t *testing.T) {
	// Set each field alone, giving a named option or a color a real one.
	names := map[string]string{
		"Flow": Right, "Overflow": Clip, "OverflowX": Clip, "OverflowY": Clip, "HorizontalAlign": Center, "VerticalAlign": Center,
		"TextAlign": Center, "Face": Block, "Weight": Black, "TextOverflow": Ellipsis, "Decoration": Underline,
		"Background": "#101418", "Color": "#101418", "BorderColor": "#101418", "Tint": "#101418",
	}
	for i := range reflect.TypeFor[Style]().NumField() {
		var style Style
		field := reflect.ValueOf(&style).Elem().Field(i)
		name := reflect.TypeFor[Style]().Field(i).Name
		if option, ok := names[name]; ok {
			field.SetString(option)
		} else {
			setField(t, field, 2)
		}
		if wireStyle(&style) == nil {
			t.Errorf("%s encodes as nothing", name)
		}
	}
	if wireStyle(&Style{}) != nil || wireStyle(nil) != nil {
		t.Error("an empty style encodes as something")
	}
}

// expectOptions checks that wire holds each option, under a value of its own.
func expectOptions[T ~int32](t *testing.T, wire map[string]T, options ...string) {
	t.Helper()
	seen := map[T]string{}
	for _, option := range options {
		value, ok := wire[option]
		if other, used := seen[value]; !ok || used {
			t.Errorf("%s encodes as %T %d, known: %v, as %q does", option, value, value, ok, other)
		}
		seen[value] = option
	}
}

// TestOptionsEncode gives each option a wire value of its own.
func TestOptionsEncode(t *testing.T) {
	// Most options are named after their wire values.
	expectOptions(t, flows, Down, Right, DownWrap, RightWrap)
	expectOptions(t, overflows, Squish, Clip, Scroll, Visible)
	expectOptions(t, faces, Body, Block, Serif)
	expectOptions(t, weights, Thin, Light, Normal, Medium, SemiBold, Bold, Black)
	expectOptions(t, textOverflows, Ellipsis, Shrink, Clip)
	expectOptions(t, decorations, Underline, Strike)
	expectOptions(t, shapes, Down, Right, Up, Left, Radial)
	expectOptions(t, scalings, Fit, Cover, Stretch, FitWidth, FitHeight, None)
	expectOptions(t, heroLooks, Small, Card, Icon, Vertical, TopBar, Minimap)
	expectOptions(t, hudParts,
		TopBar, Minimap, LevelUp, OwnHealth, Ammo, Souls, Abilities, Status, Stats, HeroPicker, BrokerCountdown,
		MinimapPlayers, Inventory, Crosshair, CastFailed, EventIndicators, StatusIndicators, KillFeed, Objectives,
		Hints, OffscreenAttackers, DamagedTarget, DamageReport, TestingTools, PlaytestNotice, ShopPrompt, UnitMarkers,
		FlexSlotNotice, AbilityReminders, Quickbuy, All,
	)

	// The easings and alignments share names or values, so each has its own.
	expectOptions(t, map[string]uipb.Easing{
		EaseOut: easing(EaseOut), EaseIn: easing(EaseIn), EaseInOut: easing(EaseInOut), Linear: easing(Linear),
	}, EaseOut, EaseIn, EaseInOut, Linear)
	expectOptions(t, map[string]uipb.Align{Left: align(Left), Center: align(Center), Right: align(Right)}, Left, Center, Right)
	if align(Left) != align(Top) || align(Right) != align(Bottom) {
		t.Error("an alignment down encodes as another than across")
	}
}

// TestLengthsAndEdges encodes each form of a length and of edges.
func TestLengthsAndEdges(t *testing.T) {
	// A length is unset, pixels, a percent, the children's or what is left.
	if length(Length{}) != nil || length(Px(0)).GetPixels() != 0 || length(Px(8)).GetPixels() != 8 || length(Percent(50)).GetPercent() != 50 ||
		!length(FitChildren).GetFitChildren() || length(Fill).GetFill() != 1 {
		t.Error("a length encodes as another")
	}

	// Edges name every side, both axes, or each side from the top.
	for _, test := range []struct {
		edges Edges
		want  *uipb.Edges
	}{
		{Edges{1}, &uipb.Edges{Top: 1, Right: 1, Bottom: 1, Left: 1}},
		{Edges{1, 2}, &uipb.Edges{Top: 1, Right: 2, Bottom: 1, Left: 2}},
		{Edges{1, 2, 3}, &uipb.Edges{Top: 1, Right: 2, Bottom: 3}},
		{Edges{1, 2, 3, 4}, &uipb.Edges{Top: 1, Right: 2, Bottom: 3, Left: 4}},
	} {
		if got := edges(test.edges); !got.EqualVT(test.want) {
			t.Errorf("edges(%v) = %v, want %v", test.edges, got, test.want)
		}
	}
}

// TestColor reads a color with and without alpha, and nothing else.
func TestColor(t *testing.T) {
	for value, want := range map[string]uint32{
		"#101418": 0x101418ff, "101418": 0x101418ff, "#10141880": 0x10141880, "#fff": 0, "red": 0, "#10141g": 0, "": 0,
	} {
		if got := color(value); got != want {
			t.Errorf("color(%q) = %#x, want %#x", value, got, want)
		}
	}
}

// TestGradient spaces the colors evenly past the places given.
func TestGradient(t *testing.T) {
	stops := gradient(&Gradient{Colors: []string{"#000000", "#808080", "#ffffff"}, At: []float32{0.25}}).GetStops()
	if len(stops) != 3 || stops[0].GetAt() != 0.25 || stops[1].GetAt() != 0.5 || stops[2].GetAt() != 1 {
		t.Errorf("the colors sit at %v", stops)
	}
	if stops := gradient(&Gradient{Colors: []string{"#000000"}}).GetStops(); len(stops) != 1 || stops[0].GetAt() != 0 {
		t.Errorf("one color sits at %v", stops)
	}
}

// TestShapesOfMotion encodes what a transform, a curve and a clip take from
// lists of each length.
func TestShapesOfMotion(t *testing.T) {
	// One scale factor scales both ways, and an unset one neither.
	moved := transform(&Style{Translate: []float32{4}, Scale: []float32{2}, Origin: []float32{0, 50}})
	if moved.GetTranslateX() != 4 || moved.GetTranslateY() != 0 || moved.GetScaleX() != 2 || moved.GetScaleY() != 2 || moved.GetOriginY() != 50 {
		t.Errorf("the transform is %v", moved)
	}
	if turned := transform(&Style{Rotate: 90}); turned.ScaleX != nil || turned.OriginX != nil || turned.GetRotate() != 90 {
		t.Errorf("the turn is %v", turned)
	}

	// A curve needs four numbers, and a box four sides.
	if transition(&Transition{Curve: []float32{0, 0, 1, 1}}).GetCurve().GetX2() != 1 || transition(&Transition{Curve: []float32{1}}).GetCurve().GetX1() != 0 {
		t.Error("a curve encodes as another")
	}
	if clip(&Clipping{Rect: []float32{1, 2, 3, 4}}).GetRect().GetLeft() != 4 {
		t.Error("a box clips as another")
	}
	if slice := clip(&Clipping{Sweep: 90, Center: []float32{10, 20}}).GetRadial(); slice.GetSweep() != 90 || slice.GetCenterY() != 20 {
		t.Errorf("a slice clips as %v", slice)
	}
}

// TestClock writes its time in each format.
func TestClock(t *testing.T) {
	for format, want := range map[ClockFormat]uipb.ClockFormat{
		"": 0, ClockMinutes: 0, ClockSeconds: uipb.ClockFormat_CLOCK_FORMAT_SECONDS, ClockTenths: uipb.ClockFormat_CLOCK_FORMAT_TENTHS,
	} {
		if got := clock(&Clock{Seconds: 30, Format: format}); got.GetFormat() != want || got.GetSeconds() != 30 {
			t.Errorf("the format %q encodes as %v", format, got)
		}
	}
}
