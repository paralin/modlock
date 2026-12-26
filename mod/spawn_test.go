package mod

import (
	"slices"
	"testing"
)

// TestSpawns tells of each living hero that enters play once a frame, however
// often the game repeats its event, and never of a placeholder or a fallen one.
func TestSpawns(t *testing.T) {
	// Watch spawns, and the event they arrive as.
	heldReg := defaultRegistry
	defaultRegistry = Registry{}
	t.Cleanup(func() { defaultRegistry = heldReg })
	h := useHost(t)
	held := spawns
	spawns = spawnTracker{}
	t.Cleanup(func() { spawns = held })
	var heard []string
	OnSpawn(func(player Player, pawn *Pawn) {
		if player != PlayerOf(2) || pawn.GetHero() != 6 {
			t.Errorf("heard of %v with %v", player, pawn)
		}
		heard = append(heard, "spawn")
	})
	if result, err := registered.Start(&StartEvent{}); err != nil || !slices.Equal(result.GetModifierEvents(), []string{respawnedEvent}) {
		t.Fatalf("asked for %v, %v", result, err)
	}
	OnModifierEvent(respawnedEvent, func(*ModifierFiredEvent) { heard = append(heard, "event") })
	respawned := func(player int32) {
		_ = registered.ModifierFired(&ModifierFiredEvent{Name: respawnedEvent, Player: player})
	}

	// Neither a slot without a player, a placeholder nor a fallen hero counts.
	respawned(-1)
	respawned(2)
	h.pawns[2] = &Pawn{Health: 100}
	respawned(2)
	h.pawns[2] = &Pawn{Hero: 6}
	respawned(2)
	if slices.Contains(heard, "spawn") {
		t.Fatalf("heard %q without a living hero", heard)
	}

	// A living hero counts once in each frame.
	heard = nil
	h.pawns[2] = &Pawn{Hero: 6, Health: 100}
	respawned(2)
	respawned(2)
	_ = registered.Frame(&FrameEvent{})
	respawned(2)
	if want := []string{"spawn", "event", "event", "spawn", "event"}; !slices.Equal(heard, want) {
		t.Fatalf("heard %q, want %q", heard, want)
	}
}
