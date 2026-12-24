package ui

import (
	"encoding/hex"
	"testing"

	uipb "github.com/paralin/modlock/src/wasm/ui"
)

// TestConformance checks that every element, property and timeline step encodes to
// what the schema gives it, as each other mod library's does. It compares the
// messages rather than their bytes, since the codecs order a message's fields
// each in their own way.
func TestConformance(t *testing.T) {
	// Draw each element on a screen of its own. This library leaves out a style
	// whose every value is the default, which the others send empty.
	for _, c := range conformingElements {
		got, want := render(nil, &view{}, c.draw, nil, nil).nodes["0"], &uipb.Node{}
		decode(t, c.want, want)
		if want.Style.EqualVT(emptyStyle) {
			want.Style = nil
		}
		if !got.EqualVT(want) {
			t.Errorf("%s\n got %v\nwant %v", c.name, got, want)
		}
	}

	// Take each step.
	for _, c := range conformingSteps {
		got, want := wireTimelineStep(&c.step), &uipb.TimelineStep{}
		decode(t, c.want, want)
		if !got.EqualVT(want) {
			t.Errorf("%s\n got %v\nwant %v", c.name, got, want)
		}
	}

	// Hide the whole HUD.
	v, want := &view{}, &uipb.Node{}
	for _, part := range everyPart {
		v.hud = append(v.hud, hudParts[part])
	}
	decode(t, conformingHud, want)
	if got := render(nil, v, nil, nil, nil).nodes[""]; !got.EqualVT(want) {
		t.Errorf("the HUD\n got %v\nwant %v", got, want)
	}
}

// decode reads the message whose encoding digits holds in hex.
func decode(t *testing.T, digits string, into interface{ UnmarshalVT(data []byte) error }) {
	t.Helper()
	data, err := hex.DecodeString(digits)
	if err != nil {
		t.Fatal(err)
	}
	if err := into.UnmarshalVT(data); err != nil {
		t.Fatal(err)
	}
}
