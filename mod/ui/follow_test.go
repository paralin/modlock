package ui

import (
	"testing"

	"github.com/paralin/modlock/mod"
	uipb "github.com/paralin/modlock/src/wasm/ui"
)

// TestFollowing hears a player's actions, overlays and placement only while the
// mod follows them, and tells the screen which to report.
func TestFollowing(t *testing.T) {
	// Follow each, and send one event of each.
	l, client := useLibrary(t)
	p := mod.PlayerOf(0)
	heard := map[string]int{}
	events := func() {
		clear(heard)
		l.act(&mod.UiActionEvent{Action: mod.GameActionScoreboard, Phase: mod.ActionPhasePressed})
		l.overlaid(&mod.UiOverlayEvent{Overlay: mod.OverlayShop})
		l.placed(&mod.UiPlacementEvent{Measured: []*uipb.Measured{{Name: "wheel", Bounds: &mod.Bounds{}}}})
	}
	events()
	if len(heard) != 0 {
		t.Fatalf("heard %v while following nothing", heard)
	}
	FollowAction(p, mod.GameActionScoreboard, func(_ mod.Player, phase mod.ActionPhase) {
		if phase == mod.ActionPhasePressed {
			heard["action"]++
		}
	})
	FollowOverlay(p, func(_ mod.Player, overlay mod.Overlay) {
		if overlay == mod.OverlayShop {
			heard["overlay"]++
		}
	})
	FollowPlacement(p, func(_ mod.Player, placement Placement) {
		if placement.Measured["wheel"] != nil {
			heard["placement"]++
		}
	})
	events()
	root := client.nodes[""]
	if heard["action"] != 1 || heard["overlay"] != 1 || heard["placement"] != 1 {
		t.Fatalf("heard %v, want each once", heard)
	}
	if len(root.GetGameActions()) != 1 || !root.GetFollowsOverlay() || !root.GetFollowsPlacement() {
		t.Fatalf("the screen reports %v", root)
	}

	// Stop following.
	FollowAction(p, mod.GameActionScoreboard, nil)
	FollowOverlay(p, nil)
	FollowPlacement(p, nil)
	events()
	root = client.nodes[""]
	if len(heard) != 0 || len(root.GetGameActions()) != 0 || root.GetFollowsOverlay() || root.GetFollowsPlacement() {
		t.Fatalf("still heard %v on %v", heard, root)
	}
}

// TestAbilitySlot reads only the four slots of the ability bar.
func TestAbilitySlot(t *testing.T) {
	for node, want := range map[string]int{"ability:0": 0, "ability:3": 3, "ability:4": -1, "ability:": -1, "ability:00": -1, "0": -1} {
		slot, ok := abilitySlot(node)
		if ok != (want >= 0) || ok && slot != want {
			t.Errorf("abilitySlot(%q) = %d, %v, want %d", node, slot, ok, want)
		}
	}
}
