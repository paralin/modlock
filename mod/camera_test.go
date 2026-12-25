package mod

import (
	"errors"
	"testing"

	abilitiespb "github.com/paralin/modlock/src/wasm/abilities"
	entitiespb "github.com/paralin/modlock/src/wasm/entities"
	playerspb "github.com/paralin/modlock/src/wasm/players"
)

// TestOrbitCamera needs a hero, whose view and wheel it switches together.
func TestOrbitCamera(t *testing.T) {
	// Refuse a player without a hero.
	h := useHost(t)
	if err := SetOrbitCamera(PlayerOf(0), true); err == nil {
		t.Fatal("a player without a hero got the orbit camera")
	}

	// Switch both, and report the one the host refuses.
	h.pawns[0] = &Pawn{Entity: 40}
	h.methods["HoldModifierState"] = func(data []byte) (message, error) {
		request := &abilitiespb.HoldModifierStateRequest{}
		if err := request.UnmarshalVT(data); err != nil {
			return nil, err
		}
		if request.GetEntity() != 40 || !request.GetActive() {
			t.Errorf("held %v", request)
		}
		return nil, nil
	}
	if err := SetOrbitCamera(PlayerOf(0), true); err == nil || err.Error() != "no method WriteField" {
		t.Fatalf("a refused view gave %v", err)
	}
	h.methods["WriteField"] = func([]byte) (message, error) { return nil, nil }
	if err := SetOrbitCamera(PlayerOf(0), true); err != nil {
		t.Fatal(err)
	}
}

// TestEntityCamera leaves unset options to the host, moves while open, and
// closes once.
func TestEntityCamera(t *testing.T) {
	// Open a camera with only a field of view.
	h := useHost(t)
	if _, err := OpenEntityCamera(PlayerOf(0), EntityCameraOptions{}); err == nil {
		t.Fatal("opened a camera the host refused")
	}
	h.methods["OpenEntityCamera"] = func(data []byte) (message, error) {
		request := &playerspb.EntityCameraRequest{}
		if err := request.UnmarshalVT(data); err != nil {
			return nil, err
		}
		if request.GetFov() != 70 || request.ZNear != nil || request.ZFar != nil || request.GetPosition().GetZ() != 128 {
			t.Errorf("opened %v", request)
		}
		return &entitiespb.EntityResponse{Entity: 41}, nil
	}
	camera, err := OpenEntityCamera(PlayerOf(0), EntityCameraOptions{FOV: 70, Position: Vector{Z: 128}})
	if err != nil || camera.Entity() != 41 {
		t.Fatalf("opened %v, %v", camera, err)
	}

	// Move it and set its view apart.
	moves := []*playerspb.MoveEntityCameraRequest{}
	h.methods["MoveEntityCamera"] = func(data []byte) (message, error) {
		request := &playerspb.MoveEntityCameraRequest{}
		moves = append(moves, request)
		return nil, request.UnmarshalVT(data)
	}
	if err := errors.Join(camera.Move(Vector{X: 8}, Angles{Roll: 180}), camera.SetFOV(50)); err != nil {
		t.Fatal(err)
	}
	if len(moves) != 2 || moves[0].GetPosition().GetX() != 8 || moves[0].Fov != nil || moves[1].GetFov() != 50 {
		t.Fatalf("moved by %v", moves)
	}

	// Close it twice, which asks the host once and ends its moves.
	closed := 0
	h.methods["Unwatch"] = func([]byte) (message, error) { closed++; return nil, nil }
	if err := errors.Join(camera.Stop(), camera.Stop()); err != nil || closed != 1 {
		t.Fatalf("closed %d times, %v", closed, err)
	}
	if camera.Move(Vector{}, Angles{}) == nil || camera.SetFOV(90) == nil || len(moves) != 2 {
		t.Fatal("a stopped camera still moves")
	}
}
