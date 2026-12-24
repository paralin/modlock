package sandbox

import (
	"github.com/paralin/modlock/src/geometry"
	"github.com/paralin/modlock/src/wasm"
	"github.com/paralin/modlock/src/wasm/movement"
	"github.com/pkg/errors"
)

// teleport places the stand-in pawn at once and turns its aim and camera, as
// the host's Teleport does. Like the game's teleport, it keeps the pawn's
// velocity unless the request sets one.
func (s *Sandbox) teleport(_ *caller, request *movement.TeleportRequest) error {
	// Place the living pawn, then turn its camera.
	occupied, err := s.living(request.GetPlayer())
	if err != nil {
		return err
	}
	velocity := occupied.pawn.GetVelocity()
	if request.Velocity != nil {
		velocity = request.GetVelocity()
	}
	occupied.place(request.GetPosition(), request.GetFacing(), velocity)
	occupied.pawn.CameraAngles = copyAngles(request.GetFacing())
	return nil
}

// movePlayer sets the stand-in pawn's pose for this step, as the host's
// MovePlayer does: at once, with the velocity the request gives or none, and
// the camera left alone. A recording interpolates by calling it each frame.
func (s *Sandbox) movePlayer(_ *caller, request *movement.MovePlayerRequest) error {
	occupied, err := s.living(request.GetPlayer())
	if err == nil {
		occupied.place(request.GetPosition(), request.GetFacing(), request.GetVelocity())
	}
	return err
}

// watchMovement starts or stops movement samples for one slot on later
// Frame events, as the host's WatchMovement does.
func (s *Sandbox) watchMovement(_ *caller, request *movement.WatchMovementRequest) error {
	slot := request.GetPlayer()
	if slot < 0 || slot >= maxPlayerSlots {
		return errors.New("no player has that slot")
	}
	s.roster.watched[slot] = request.GetWatch()
	return nil
}

// frameEvent is the Frame the sandbox delivers: the tick, the elapsed time,
// and a movement sample of each watched, living stand-in pawn in slot order.
func (s *Sandbox) frameEvent(elapsed float64) *wasm.FrameEvent {
	event := &wasm.FrameEvent{Tick: s.tick, TimeSeconds: elapsed}
	for slot, occupied := range s.roster.occupied() {
		if !s.roster.watched[slot] || occupied.pawn.GetHealth() <= 0 {
			continue
		}
		pawn := occupied.pawn
		event.Movement = append(event.Movement, &movement.MovementSample{
			Player:   slot,
			Pawn:     pawn.GetEntity(),
			Position: copyVec3(pawn.GetPosition()),
			Velocity: copyVec3(pawn.GetVelocity()),
			Grounded: true,
		})
	}
	return event
}

// living returns the seat in slot when its stand-in pawn is alive, or the
// host's error.
func (s *Sandbox) living(slot int32) (*seat, error) {
	occupied, err := s.roster.player(slot)
	if err == nil && occupied.pawn.GetHealth() <= 0 {
		return nil, errors.New("the player has no live hero")
	}
	return occupied, err
}

// place stands the seat's living pawn at position, aimed at facing and moving
// at velocity, and keeps the position for the seat's next pawn.
func (occupied *seat) place(position *geometry.Vec3, facing *geometry.EulerAngles, velocity *geometry.Vec3) {
	// Keep the position, and pose the pawn there.
	occupied.position = copyVec3(position)
	pawn := occupied.pawn
	pawn.Position = copyVec3(position)
	pawn.EyePosition = eyePosition(pawn.Position)
	pawn.EyeAngles = copyAngles(facing)
	pawn.Velocity = copyVec3(velocity)
}

// copyAngles copies a, reading missing angles as facing ahead.
func copyAngles(a *geometry.EulerAngles) *geometry.EulerAngles {
	if a == nil {
		return &geometry.EulerAngles{}
	}
	return a.CloneVT()
}
