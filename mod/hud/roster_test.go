package hud

import (
	"slices"
	"strings"
	"testing"

	"github.com/paralin/modlock/mod"
	"github.com/paralin/modlock/mod/theme"
)

// TestRoster lists players up to the most it shows, each with a portrait where
// they have a hero and an avatar where they have an account.
func TestRoster(t *testing.T) {
	// Without rows there is no roster.
	if (Roster{}).Render() != nil {
		t.Fatal("an empty roster is drawn")
	}

	// Show one of everything, and more players than fit.
	hero := mod.Heroes[0]
	rows := []RosterRow{
		{Name: "Ada", Self: true, Hero: hero.ID, Activity: "Free roam", SteamID: 7},
		{Name: "Bo", Activity: "Choosing"},
	}
	d := draw(Roster{Rows: rows, Top: new(float32(90))})
	expectTexts(t, d, "ADA", "Free roam", "BO", "Choosing")
	if !slices.Equal(d.images, []string{hero.Portrait}) || !slices.Equal(d.avatars, []uint64{7}) || len(d.buttons) != 0 {
		t.Errorf("the roster shows %q, %v and %d buttons", d.images, d.avatars, len(d.buttons))
	}
	if d.panels[0].Style.Margin[0] != 90 {
		t.Errorf("the roster sits at %v", d.panels[0].Style.Margin)
	}
	if d := draw(Roster{Rows: make([]RosterRow, RosterRows+3)}); len(d.labels) != 2*RosterRows {
		t.Errorf("the roster shows %d rows, want %d", len(d.labels)/2, RosterRows)
	}
}

// TestRosterRowPresses makes a row a button only with a press to run.
func TestRosterRowPresses(t *testing.T) {
	pressed := 0
	d := draw(Roster{Rows: []RosterRow{{Name: "Ada", OnPress: func(mod.Player) { pressed++ }}, {Name: "Bo"}}})
	if len(d.buttons) != 1 {
		t.Fatalf("the roster has %d buttons, want 1", len(d.buttons))
	}
	if d.buttons[0].OnPress(mod.PlayerOf(0)); pressed != 1 {
		t.Fatalf("the press ran %d times", pressed)
	}
}

// TestRosterPortraitEdge marks the viewing player's own row and the selected
// one in the accent.
func TestRosterPortraitEdge(t *testing.T) {
	for _, row := range []RosterRow{{}, {Self: true}, {Selected: true}} {
		accent := false
		for _, p := range draw(rosterRow(row, 0)).panels {
			if p.Style.Background == string(theme.Accent) {
				accent = true
			}
		}
		if accent != (row.Self || row.Selected) {
			t.Errorf("%+v accent edge = %v", row, accent)
		}
	}
}

// TestRosterKey changes with whatever the roster shows, and with nothing it
// does not.
func TestRosterKey(t *testing.T) {
	// Change each part of a row.
	row := RosterRow{Name: "Ada", Hero: 6, Activity: "Free roam", SteamID: 7}
	keys := map[string]bool{RosterKey([]RosterRow{row}): true}
	for _, change := range []func(*RosterRow){
		func(r *RosterRow) { r.Name = "Bo" },
		func(r *RosterRow) { r.Hero = 7 },
		func(r *RosterRow) { r.Activity = "Racing" },
		func(r *RosterRow) { r.SteamID = 0 },
		func(r *RosterRow) { r.Self = true },
		func(r *RosterRow) { r.Selected = true },
		func(r *RosterRow) { r.OnPress = func(mod.Player) {} },
	} {
		changed := row
		change(&changed)
		keys[RosterKey([]RosterRow{changed})] = true
	}
	if len(keys) != 8 {
		t.Errorf("8 different rosters have %d keys", len(keys))
	}

	// Rows past the last one shown change nothing.
	full := make([]RosterRow, RosterRows)
	if RosterKey(full) != RosterKey(append(full, row)) {
		t.Error("a row that is not shown changes the key")
	}
}

// TestClipShortens cuts a long name at a word, or mid-word when it is one.
func TestClipShortens(t *testing.T) {
	for text, want := range map[string]string{
		"SHORT":                                 "SHORT",
		"EXACTLY10C":                            "EXACTLY10C",
		"THE LONG NAME":                         "THE LONG\u2026",
		"UNBROKENNAME":                          "UNBROKENN\u2026",
		"\u00c9\u00c9 \u00c9\u00c9\u00c9\u00c9": "\u00c9\u00c9 \u00c9\u00c9\u00c9\u00c9",
	} {
		if got := clip(text, 10); got != want {
			t.Errorf("clip(%q) = %q, want %q", text, got, want)
		}
	}
	if got := clip(strings.Repeat("A", 30), rosterName); len([]rune(got)) != rosterName {
		t.Errorf("a clipped name has %d characters, want %d", len([]rune(got)), rosterName)
	}
}
