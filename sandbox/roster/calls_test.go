package roster

import (
	"math"
	"strings"
	"testing"

	"github.com/paralin/modlock/sandbox/hostcall"
	"github.com/paralin/modlock/src/geometry"
	"github.com/paralin/modlock/src/wasm/movement"
	"github.com/paralin/modlock/src/wasm/players"
)

// TestPlacePawn places a pawn by Teleport, which turns the camera too, and by
// MovePlayer, which snaps each step the way the host does and leaves it alone.
func TestPlacePawn(t *testing.T) {
	r := New(human)

	// The stand-in human starts at the origin; Teleport places them and
	// turns the camera, and Pawn reads the new pose.
	if err := call(r, mod, "Teleport", &movement.TeleportRequest{Position: &geometry.Vec3{X: 10, Y: 20, Z: 30}, Facing: &geometry.EulerAngles{Yaw: 90}, Velocity: &geometry.Vec3{X: 1}}).GetError(); err != "" {
		t.Fatalf("Teleport: %s", err)
	}
	pawn := mustPawn(t, r, mod, 0)
	if pawn.GetPosition().GetX() != 10 || pawn.GetPosition().GetY() != 20 || pawn.GetPosition().GetZ() != 30 {
		t.Fatalf("teleported position = %+v, want 10,20,30", pawn.GetPosition())
	}
	if pawn.GetEyeAngles().GetYaw() != 90 || pawn.GetCameraAngles().GetYaw() != 90 {
		t.Fatalf("teleported angles eye=%+v camera=%+v, want yaw 90", pawn.GetEyeAngles(), pawn.GetCameraAngles())
	}
	if pawn.GetVelocity().GetX() != 1 {
		t.Fatalf("teleported velocity = %+v, want x 1", pawn.GetVelocity())
	}

	// MovePlayer snaps this step and leaves the camera where Teleport turned it.
	if err := call(r, mod, "MovePlayer", &movement.MovePlayerRequest{Position: &geometry.Vec3{X: 40, Y: 50, Z: 0}, Facing: &geometry.EulerAngles{Yaw: 180, Pitch: 10}, Velocity: &geometry.Vec3{Y: 3}}).GetError(); err != "" {
		t.Fatalf("MovePlayer: %s", err)
	}
	pawn = mustPawn(t, r, mod, 0)
	if pawn.GetPosition().GetX() != 40 || pawn.GetPosition().GetY() != 50 {
		t.Fatalf("moved position = %+v, want 40,50,0", pawn.GetPosition())
	}
	if pawn.GetEyeAngles().GetYaw() != 180 || pawn.GetEyeAngles().GetPitch() != 10 {
		t.Fatalf("moved eye angles = %+v, want yaw 180 pitch 10", pawn.GetEyeAngles())
	}
	if pawn.GetCameraAngles().GetYaw() != 90 {
		t.Fatalf("MovePlayer turned the camera to %+v, want yaw 90", pawn.GetCameraAngles())
	}
	if pawn.GetVelocity().GetY() != 3 {
		t.Fatalf("moved velocity = %+v, want y 3", pawn.GetVelocity())
	}

	// A Teleport without a velocity keeps the pawn moving as it was, as the
	// game's teleport does.
	if err := call(r, mod, "Teleport", &movement.TeleportRequest{Position: &geometry.Vec3{X: 40, Y: 50}, Facing: &geometry.EulerAngles{Yaw: 90}}).GetError(); err != "" {
		t.Fatalf("Teleport: %s", err)
	}
	if pawn = mustPawn(t, r, mod, 0); pawn.GetVelocity().GetY() != 3 {
		t.Fatalf("Teleport without a velocity left %+v, want y 3", pawn.GetVelocity())
	}
}

// TestWatchMovement samples a pawn only while a mod watches it.
func TestWatchMovement(t *testing.T) {
	// Stand the human somewhere, unwatched.
	r := New(human)
	if err := call(r, mod, "Teleport", &movement.TeleportRequest{Position: &geometry.Vec3{X: 40, Y: 50}, Facing: &geometry.EulerAngles{Yaw: 90}}).GetError(); err != "" {
		t.Fatalf("Teleport: %s", err)
	}
	if got := r.Movement(); len(got) != 0 {
		t.Fatalf("unwatched samples = %d, want none", len(got))
	}

	// Watch them, then stop.
	if err := call(r, mod, "WatchMovement", &movement.WatchMovementRequest{Player: 0, Watch: true}).GetError(); err != "" {
		t.Fatalf("WatchMovement on: %s", err)
	}
	samples := r.Movement()
	if len(samples) != 1 || samples[0].GetPlayer() != 0 || samples[0].GetPosition().GetX() != 40 || !samples[0].GetGrounded() || samples[0].GetPawn() == 0 {
		t.Fatalf("watched samples = %+v, want slot 0 at 40,50", samples)
	}
	if err := call(r, mod, "WatchMovement", &movement.WatchMovementRequest{Player: 0, Watch: false}).GetError(); err != "" {
		t.Fatalf("WatchMovement off: %s", err)
	}
	if got := r.Movement(); len(got) != 0 {
		t.Fatalf("after unwatch, samples = %d, want none", len(got))
	}
}

// TestMoveRefusesNoPawn refuses to move a player who has no living pawn.
func TestMoveRefusesNoPawn(t *testing.T) {
	// Refuse a slot nobody holds, or that no server has.
	r := New(human)
	if err := call(r, mod, "Teleport", &movement.TeleportRequest{Player: 7}).GetError(); err == "" {
		t.Fatal("Teleport of a missing slot was accepted")
	}
	if err := call(r, mod, "WatchMovement", &movement.WatchMovementRequest{Player: 99, Watch: true}).GetError(); err == "" {
		t.Fatal("WatchMovement of an invalid slot was accepted")
	}

	// Refuse to move a spectator, who gives no samples even while watched.
	if err := callPlayer(r, mod, "Spectate", 0).GetError(); err != "" {
		t.Fatalf("Spectate: %s", err)
	}
	if err := call(r, mod, "MovePlayer", &movement.MovePlayerRequest{Position: &geometry.Vec3{X: 1}}).GetError(); err == "" {
		t.Fatal("MovePlayer on a spectator was accepted")
	}
	if err := call(r, mod, "WatchMovement", &movement.WatchMovementRequest{Player: 0, Watch: true}).GetError(); err != "" {
		t.Fatalf("WatchMovement on spectator: %s", err)
	}
	if got := r.Movement(); len(got) != 0 {
		t.Fatalf("spectator samples = %d, want none", len(got))
	}

	// A hero brings them back, still watched.
	if err := callSelect(r, mod, 0, 15, 2).GetError(); err != "" {
		t.Fatalf("SelectHero after spectate: %s", err)
	}
	if got := r.Movement(); len(got) != 1 {
		t.Fatalf("after SelectHero, samples = %d, want 1", len(got))
	}
}

// TestWatchBots samples each watched, living pawn in slot order.
func TestWatchBots(t *testing.T) {
	// Watch the human and a bot.
	r := New(human)
	bot := mustAddBot(t, r, mod, &players.BotOptions{
		Name:     "Abrams",
		Team:     3,
		Hero:     &players.BotOptions_HeroId{HeroId: 4},
		Position: &geometry.Vec3{X: 5, Y: 6, Z: 7},
	})
	if err := call(r, mod, "WatchMovement", &movement.WatchMovementRequest{Player: bot, Watch: true}).GetError(); err != "" {
		t.Fatalf("WatchMovement bot: %s", err)
	}
	if err := call(r, mod, "WatchMovement", &movement.WatchMovementRequest{Player: 0, Watch: true}).GetError(); err != "" {
		t.Fatalf("WatchMovement human: %s", err)
	}
	if got := r.Movement(); len(got) != 2 || got[0].GetPlayer() != 0 || got[1].GetPlayer() != bot {
		t.Fatalf("two watched samples = %v", slotsOfSamples(got))
	}

	// Kill the bot, which leaves the human's sample.
	if err := callPlayer(r, mod, "Kill", bot).GetError(); err != "" {
		t.Fatalf("Kill bot: %s", err)
	}
	if got := r.Movement(); len(got) != 1 || got[0].GetPlayer() != 0 {
		t.Fatalf("after killing the bot, samples = %v, want only the human", slotsOfSamples(got))
	}
}

// slotsOfSamples returns each sample's slot.
func slotsOfSamples(samples []*movement.MovementSample) []int32 {
	slots := make([]int32, len(samples))
	for i, sample := range samples {
		slots[i] = sample.GetPlayer()
	}
	return slots
}

// TestMoveRefusesNonfinite leaves a hero where it is when a call moves it by
// NaN, or by a number past float32's range.
func TestMoveRefusesNonfinite(t *testing.T) {
	r := New(human)
	at := &geometry.Vec3{X: 10, Y: 20, Z: 30}
	if err := call(r, mod, "Teleport", &movement.TeleportRequest{Position: at}).GetError(); err != "" {
		t.Fatalf("Teleport: %s", err)
	}
	bad := &geometry.Vec3{X: math.NaN()}
	for name, request := range map[string]hostcall.Message{
		"Teleport position":   &movement.TeleportRequest{Position: bad},
		"Teleport facing":     &movement.TeleportRequest{Facing: &geometry.EulerAngles{Yaw: math.Inf(1)}},
		"Teleport velocity":   &movement.TeleportRequest{Velocity: &geometry.Vec3{Z: 1e300}},
		"MovePlayer position": &movement.MovePlayerRequest{Position: bad},
		"MovePlayer velocity": &movement.MovePlayerRequest{Velocity: bad},
	} {
		method, _, _ := strings.Cut(name, " ")
		if err := call(r, mod, method, request).GetError(); err != errNonfinite.Error() {
			t.Errorf("%s: error %q, want %q", name, err, errNonfinite)
		}
	}
	if got := mustPawn(t, r, mod, 0).GetPosition(); got.GetX() != at.X || got.GetY() != at.Y || got.GetZ() != at.Z {
		t.Fatalf("the hero moved to %+v, want %+v", got, at)
	}
}
