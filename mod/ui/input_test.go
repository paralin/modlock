package ui

import (
	"slices"
	"testing"

	"github.com/paralin/modlock/mod"
	uipb "github.com/paralin/modlock/src/wasm/ui"
)

// TestInputsHearTheirChanges hands each input's change to its handler as the
// type the input holds, and nothing to a disabled input.
func TestInputsHearTheirChanges(t *testing.T) {
	// Name each input with a change and what its handler should hear.
	var heard []any
	hear := func(value any) { heard = append(heard, value) }
	p := mod.PlayerOf(0)
	inputs := []struct {
		name   string
		draw   func(disabled bool) Node
		change *mod.UiInputEvent
		want   any
	}{
		{"entry", func(disabled bool) Node {
			return Entry{Disabled: disabled, OnChange: func(_ mod.Player, text string) { hear(text) }}
		}, &mod.UiInputEvent{Value: &mod.UiInputEventText{Text: "Ada"}}, "Ada"},
		{"dropdown", func(disabled bool) Node {
			return Dropdown{Disabled: disabled, Options: []string{"a", "b"}, OnChange: func(_ mod.Player, index int) { hear(index) }}
		}, &mod.UiInputEvent{Value: &mod.UiInputEventChoice{Choice: 1}}, 1},
		{"slider", func(disabled bool) Node {
			return Slider{Disabled: disabled, OnChange: func(_ mod.Player, value float32) { hear(value) }}
		}, &mod.UiInputEvent{Value: &mod.UiInputEventNumber{Number: 0.5}}, float32(0.5)},
		{"wheel", func(disabled bool) Node {
			return Slider{Disabled: disabled, OnWheel: func(_ mod.Player, wheel *mod.Wheel) { hear(wheel != nil) }}
		}, &mod.UiInputEvent{Value: &mod.UiInputEventWheel{Wheel: &mod.Wheel{}}}, true},
		{"toggle", func(disabled bool) Node {
			return Toggle{Disabled: disabled, OnChange: func(_ mod.Player, on bool) { hear(on) }}
		}, &mod.UiInputEvent{Value: &mod.UiInputEventOn{On: true}}, true},
		{"range", func(disabled bool) Node {
			return Range{Disabled: disabled, Handles: []RangeHandle{{Name: "min"}}, OnHold: func(_ mod.Player, handle string, _ mod.ActionPhase) { hear(handle) }}
		}, &mod.UiInputEvent{Value: &mod.UiInputEventRange{Range: &mod.RangeEvent{Handle: "min", Phase: mod.ActionPhasePressed}}}, "min"},
	}

	// Change each while it is enabled, disabled, and without a handler.
	for _, input := range inputs {
		l, client := useLibrary(t)
		Show(p, input.draw(false))
		input.change.Node = client.only(t, uipb.Kind_KIND_INPUT).GetId()
		l.change(input.change)
		if !slices.Equal(heard, []any{input.want}) {
			t.Errorf("the %s heard %v, want %v", input.name, heard, input.want)
		}
		heard = nil
		Show(p, input.draw(true))
		if !client.only(t, uipb.Kind_KIND_INPUT).GetDisabled() {
			t.Errorf("the disabled %s is drawn enabled", input.name)
		}
		l.change(input.change)
		l.change(&mod.UiInputEvent{Node: "gone", Value: input.change.Value})
		if len(heard) != 0 {
			t.Errorf("the disabled %s heard %v", input.name, heard)
		}
	}
}

// TestRangeHold tells a move from a hold, and reports the values as the player
// lets go.
func TestRangeHold(t *testing.T) {
	// Hear every phase of one hold.
	var moves, changes [][]float32
	var phases []mod.ActionPhase
	p := mod.PlayerOf(0)
	r := Range{
		OnMove:   func(_ mod.Player, values []float32) { moves = append(moves, values) },
		OnHold:   func(_ mod.Player, _ string, phase mod.ActionPhase) { phases = append(phases, phase) },
		OnChange: func(_ mod.Player, values []float32) { changes = append(changes, values) },
	}
	hold := []*mod.RangeEvent{
		{Phase: mod.ActionPhasePressed, Values: []float32{0}},
		{Phase: mod.ActionPhaseMoved, Values: []float32{0.5}},
		{Phase: mod.ActionPhaseReleased, Values: []float32{1}},
		{Phase: mod.ActionPhaseCancelled, Values: []float32{0}},
	}
	for _, event := range hold {
		r.hold(p, event)
	}
	if len(moves) != 1 || moves[0][0] != 0.5 || len(changes) != 1 || changes[0][0] != 1 {
		t.Fatalf("heard the moves %v and changes %v", moves, changes)
	}
	if want := []mod.ActionPhase{mod.ActionPhasePressed, mod.ActionPhaseReleased, mod.ActionPhaseCancelled}; !slices.Equal(phases, want) {
		t.Fatalf("heard the phases %v, want %v", phases, want)
	}

	// A range without handlers hears nothing.
	for _, event := range hold {
		Range{}.hold(p, event)
	}
}
