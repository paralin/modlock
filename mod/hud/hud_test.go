package hud

import (
	"slices"
	"testing"

	"github.com/paralin/modlock/mod"
	"github.com/paralin/modlock/mod/theme"
	"github.com/paralin/modlock/mod/ui"
)

// drawing is what a component drew, in order.
type drawing struct {
	// panels are the panels, each before its children.
	panels []ui.Panel
	// buttons are the buttons.
	buttons []ui.Button
	// labels are the labels.
	labels []ui.Label
	// images are the images' sources.
	images []string
	// avatars are the Steam IDs of the avatars.
	avatars []uint64
}

// draw walks what node renders as.
func draw(node ui.Node) *drawing {
	d := &drawing{}
	d.walk(node)
	return d
}

// walk adds node and its children, rendering each component.
func (d *drawing) walk(node ui.Node) {
	switch node := node.(type) {
	case nil:
	case ui.Nodes:
		for _, child := range node {
			d.walk(child)
		}
	case ui.Panel:
		d.panels = append(d.panels, node)
		d.walk(node.Children)
	case ui.Button:
		d.buttons = append(d.buttons, node)
		d.walk(node.Children)
	case ui.Label:
		d.labels = append(d.labels, node)
	case ui.Image:
		d.images = append(d.images, node.Src)
	case ui.Avatar:
		d.avatars = append(d.avatars, node.SteamID)
	default:
		d.walk(node.Render())
	}
}

// texts returns what the labels say.
func (d *drawing) texts() []string {
	var texts []string
	for _, label := range d.labels {
		texts = append(texts, label.Text)
	}
	return texts
}

// expectTexts checks what the labels of a component say, in order.
func expectTexts(t *testing.T, d *drawing, want ...string) {
	t.Helper()
	if got := d.texts(); !slices.Equal(got, want) {
		t.Errorf("reads %q, want %q", got, want)
	}
}

// TestChoicesSelectByIndex hands the pressed choice's index to its handler, and
// lights every choice but the chosen one under the pointer.
func TestChoicesSelectByIndex(t *testing.T) {
	names := []string{"One", "Two", "Three"}
	var chosen []int
	choose := func(_ mod.Player, index int) { chosen = append(chosen, index) }
	for kind, component := range map[string]ui.Node{
		"tabs":  Tabs{Tabs: names, Selected: 1, OnSelect: choose},
		"chips": Chips{Options: names, Selected: 1, OnSelect: choose},
	} {
		d := draw(component)
		expectTexts(t, d, names...)
		chosen = nil
		for i, button := range d.buttons {
			button.OnPress(mod.PlayerOf(0))
			if (button.Hover == nil) != (i == 1) {
				t.Errorf("the %s light choice %d wrongly under the pointer", kind, i)
			}
		}
		if !slices.Equal(chosen, []int{0, 1, 2}) {
			t.Errorf("the %s chose %v", kind, chosen)
		}
	}
	if draw(Tabs{Tabs: names}).buttons[0].OnPress != nil {
		t.Error("a choice nobody hears still takes presses")
	}
}

// TestStepper steps back with the left arrow and on with the right.
func TestStepper(t *testing.T) {
	var steps []int
	d := draw(Stepper{Value: "Haze", OnStep: func(_ mod.Player, step int) { steps = append(steps, step) }})
	expectTexts(t, d, "\u2039", "Haze", "\u203a")
	for _, button := range d.buttons {
		button.OnPress(mod.PlayerOf(0))
	}
	if !slices.Equal(steps, []int{-1, 1}) {
		t.Errorf("stepped by %v", steps)
	}
}

// TestSwitch asks for the other state, with its knob on the side of its own.
func TestSwitch(t *testing.T) {
	for _, on := range []bool{false, true} {
		var asked []bool
		d := draw(Switch{On: on, Text: "Hints", OnToggle: func(_ mod.Player, on bool) { asked = append(asked, on) }})
		d.buttons[0].OnPress(mod.PlayerOf(0))
		side := map[bool]ui.Align{false: ui.Left, true: ui.Right}[on]
		if !slices.Equal(asked, []bool{!on}) || d.panels[1].Style.HorizontalAlign != side {
			t.Errorf("a switch that is on: %v asked for %v with its knob %s", on, asked, d.panels[1].Style.HorizontalAlign)
		}
	}
	if d := draw(Switch{}); len(d.labels) != 0 || d.buttons[0].OnPress != nil {
		t.Error("a bare switch has a name or a press")
	}
}

// TestAction gives a disabled action no light, no tick and no press.
func TestAction(t *testing.T) {
	press := func(mod.Player) {}
	for _, kind := range []ActionKind{Secondary, Primary, Quiet, Danger} {
		button := draw(Action{Kind: kind, OnPress: press, Text: "Ready"}).buttons[0]
		if button.Hover == nil || button.HoverSound == "" || button.OnPress == nil || button.Style.Opacity != nil {
			t.Errorf("the %q action is drawn as %+v", kind, button)
		}
	}
	d := draw(Action{Disabled: true, OnPress: press, Text: "Ready", Style: ui.Style{Height: ui.Px(60)}})
	expectTexts(t, d, "Ready")
	if button := d.buttons[0]; !button.Disabled || button.Hover != nil || button.HoverSound != "" || button.Style.Opacity == nil || button.Style.Height != ui.Px(60) {
		t.Errorf("the disabled action is drawn as %+v", button)
	}
}

// TestMeter keeps its fill from empty to full.
func TestMeter(t *testing.T) {
	for value, want := range map[float32]float32{-1: 0, 0: 0, 0.25: 0.25, 2: 1} {
		if d := draw(Meter{Value: value}); d.panels[1].Style.Scale[0] != want {
			t.Errorf("a meter at %v fills by %v, want %v", value, d.panels[1].Style.Scale[0], want)
		}
	}
	if d := draw(Meter{}); d.panels[0].Style.Width != ui.Px(160) || d.panels[0].Style.Height != ui.Px(8) {
		t.Errorf("a meter without a size is %+v", d.panels[0].Style)
	}
}

// TestPips lights the filled pips from the left, or from the right mirrored,
// and shows none of a negative total.
func TestPips(t *testing.T) {
	for _, test := range []struct {
		pips Pips
		want []bool
	}{
		{Pips{Filled: 1, Total: 3}, []bool{true, false, false}},
		{Pips{Filled: 1, Total: 3, Mirror: true}, []bool{false, false, true}},
		{Pips{Filled: 5, Total: 2}, []bool{true, true}},
		{Pips{}, []bool{}},
		{Pips{Total: -1}, []bool{}},
		{Pips{Filled: 1, Total: -1, Mirror: true}, []bool{}},
	} {
		test.pips.Tone = theme.Accent
		lit := []bool{}
		for _, pip := range draw(test.pips).panels[1:] {
			lit = append(lit, pip.Style.Background == string(theme.Accent))
		}
		if !slices.Equal(lit, test.want) {
			t.Errorf("%+v lights %v, want %v", test.pips, lit, test.want)
		}
	}
}

// TestTopStrip leaves out a heading or a line that is empty, and seats the line
// below the objective bar under a kept team bar.
func TestTopStrip(t *testing.T) {
	score := Score{Points: [2]int{1, 12}}
	expectTexts(t, draw(TopStrip{Children: score}), "1", ":", "12")
	expectTexts(t, draw(TopStrip{Heading: "Round 2", Line: "0:30", Children: score}), "Round 2", "1", ":", "12", "0:30")
	kept := draw(TopStrip{Heading: "Round 2", Line: "0:30", KeepTeamBar: true, Children: score})
	expectTexts(t, kept, "Round 2", "1", ":", "12", "0:30")
	columns := 0
	for _, panel := range kept.panels {
		if margin := panel.Style.Margin; len(margin) == 4 && (margin[0] == theme.TeamBarBottom || margin[0] == theme.ObjectiveBarBottom) {
			columns++
		}
	}
	if columns != 2 {
		t.Errorf("the strip under the team bar has %d columns, want 2", columns)
	}
}

// TestBannerAndTag draw their text in their tone, and a banner's detail only
// when it has one.
func TestBannerAndTag(t *testing.T) {
	expectTexts(t, draw(Banner{Title: "Victory", Detail: "Round 2"}), "Victory", "Round 2")
	expectTexts(t, draw(Banner{Title: "Victory"}), "Victory")
	outlined, filled := draw(Tag{Tone: theme.Danger, Text: "Lost"}), draw(Tag{Tone: theme.Danger, Text: "Lost", Filled: true})
	if outlined.labels[0].Style.Color != string(theme.Danger) || outlined.labels[0].Style.Background != "" || filled.labels[0].Style.Background != string(theme.Danger) {
		t.Errorf("the tags are drawn as %+v and %+v", outlined.labels[0].Style, filled.labels[0].Style)
	}
}

// TestTextAndPlates draws no shadow on a plate, and lets each part's own style
// win over the kit's.
func TestTextAndPlates(t *testing.T) {
	if plated, free := draw(Text{Plated: true}).labels[0], draw(Text{}).labels[0]; plated.Style.Shadow || !free.Style.Shadow {
		t.Error("text has a shadow on a plate, or none off it")
	}
	for flow, component := range map[ui.Flow]ui.Node{ui.Down: Plate{}, ui.Right: Pill{}} {
		if got := draw(component).panels[0].Style.Flow; got != flow {
			t.Errorf("%T flows %s, want %s", component, got, flow)
		}
	}
	if got := draw(Plate{Flow: ui.Right, Style: ui.Style{Background: "#000000"}}).panels[0].Style; got.Flow != ui.Right || got.Background != "#000000" {
		t.Errorf("a plate with a style of its own is drawn as %+v", got)
	}
}
