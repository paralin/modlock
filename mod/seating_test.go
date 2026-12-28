package mod

import (
	"slices"
	"testing"
	"time"
)

// TestSeat seats a player from their join until they leave, on the last seat
// the mod gave them, and brings them back after the respawn delay.
func TestSeat(t *testing.T) {
	// Start with no seats and an empty slot, which cannot be seated.
	h := useHost(t)
	heroes, respawns := recordAsks(h)
	held := seating
	seating = &seats{wishes: map[int32]*wish{}}
	t.Cleanup(func() { seating = held })
	report()
	if PlayerOf(0).Seat(Seating{Hero: "haze"}) {
		t.Fatal("seated an empty slot")
	}

	// Seat a player twice before the game is ready, which keeps the last.
	report(&Connection{Player: 0, Name: "Ada", Generation: 1, Ready: true})
	if !PlayerOf(0).Seat(Seating{Hero: "haze", Team: 2}) || !PlayerOf(0).Seat(Seating{Hero: "Calico", Team: 3}) {
		t.Fatal("a connected player was not seated")
	}
	frameAt := func(seconds float64) { _ = registered.Frame(&FrameEvent{TimeSeconds: seconds}) }
	frameAt(0)
	if want := []ask{{0, "hero_nano", 3}}; !slices.Equal(*heroes, want) {
		t.Fatalf("asked for %v, want %v", *heroes, want)
	}

	// A delay set after the seat holds for them too.
	SetRespawnDelay(2 * time.Second)
	h.pawns[0] = &Pawn{Hero: 16, Team: 3, Health: 100}
	frameAt(1)
	h.pawns[0] = &Pawn{Hero: 16, Team: 3}
	frameAt(5)
	frameAt(7)
	if !slices.Equal(*respawns, []int32{0}) {
		t.Fatalf("asked for the respawns %v", *respawns)
	}

	// The mod selects another hero and side. The seat follows, asks for nothing
	// while the hero may still load, and then asks for that one.
	h.pawns[0] = &Pawn{Hero: 16, Team: 3, Health: 100}
	*heroes = nil
	if _, err := PlayerOf(0).SelectHero("haze", 2); err != nil {
		t.Fatal(err)
	}
	frameAt(7.5)
	if len(*heroes) != 1 {
		t.Fatalf("asked at once for %v", *heroes)
	}
	frameAt(9)
	if len(*heroes) != 2 || (*heroes)[1].team != 2 {
		t.Fatalf("asked for %v, not the selected hero", *heroes)
	}
	*heroes = (*heroes)[:1]

	// The mod sends the player to the spectators, where they stay until it
	// selects a hero for them.
	h.methods["Spectate"] = func([]byte) (message, error) {
		h.pawns[0] = nil
		return nil, nil
	}
	h.pawns[0] = &Pawn{Hero: 16, Team: 3, Health: 100}
	*heroes = nil
	if err := PlayerOf(0).Spectate(); err != nil {
		t.Fatal(err)
	}
	frameAt(20)
	frameAt(40)
	if len(*heroes) != 0 {
		t.Fatalf("seated a spectator: %v", *heroes)
	}
	if _, err := PlayerOf(0).SelectHero("haze", 2); err != nil {
		t.Fatal(err)
	}
	frameAt(42)
	if len(*heroes) != 2 {
		t.Fatalf("asked for %v after the selection", *heroes)
	}
	*heroes = (*heroes)[:1]

	// The next player in the slot is seated by nobody.
	report(&Connection{Player: 0, Name: "Bo", Generation: 2, Ready: true})
	h.pawns[0] = &Pawn{Hero: 6, Team: 2, Health: 100}
	frameAt(20)
	if len(*heroes) != 1 || len(seating.wishes) != 0 {
		t.Fatalf("asked for %v and still hold %v", *heroes, seating.wishes)
	}
}
