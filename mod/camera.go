package mod

import "errors"

// EntityCameraSettleSeconds is how long an entity camera takes to settle
// after it opens. The game client blends into intro_camera from a snapshot of
// the opening view for about five seconds, interpolating pitch, yaw and roll
// as wrapped angles, so an orientation that crosses 180 degrees of roll, or
// passes over the top in pitch, during the blend swings the view the wrong
// way and stalls it. Hold the camera clear of those crossings, such as level,
// for this long after OpenEntityCamera; from then on any orientation renders
// exactly.
const EntityCameraSettleSeconds = 6

// SetOrbitCamera gives the player's hero the hideout's orbit camera, zoomed
// with the wheel, or returns the normal camera. The hideout HUD replaces the
// game HUD while it is on.
//
// The pawn's networked m_bInHideoutZone moves its client to the hideout view,
// and the wheel zooms only while the pawn holds MODIFIER_STATE_HIDEOUT_ZONE,
// since the server ignores orbit_camera_in and orbit_camera_out without it.
func SetOrbitCamera(player Player, enabled bool) error {
	// Both settings are the hero's, so there must be one.
	pawn, err := player.Pawn()
	if err != nil {
		return err
	}
	entity := pawn.GetEntity()
	if entity == 0 {
		return errors.New("the player has no hero")
	}

	// The flag picks the view; the held state lets the wheel zoom it.
	return errors.Join(
		WriteField(entity, "CCitadelPlayerPawn", "m_bInHideoutZone", FieldTypeBool, enabled),
		HoldModifierState(entity, "MODIFIER_STATE_HIDEOUT_ZONE", &enabled),
	)
}

// EntityCameraOptions configures a player's 6-DOF point_camera override.
type EntityCameraOptions struct {
	// Position is where the camera stands.
	Position Vector
	// Facing is where the camera looks, its roll included.
	Facing Angles
	// FOV is the horizontal field of view in degrees; zero uses 90.
	FOV float32
	// ZNear overrides the near clipping plane when non-zero.
	ZNear float32
	// ZFar overrides the far clipping plane when non-zero.
	ZFar float32
	// Smooth blends in from the hero over 0.5s instead of cutting on frame 1.
	Smooth bool
	// KeepControls keeps the movement keys and the left stick's forward and
	// left axes reaching movement samples while the camera is open, which the
	// stock camera-override modifier otherwise freezes, as for a cinematic.
	KeepControls bool
}

// EntityCamera drives one player's 6-DOF point_camera override while keeping
// their living hero active.
type EntityCamera struct {
	// player looks through the camera.
	player Player
	// entity is the point_camera's handle.
	entity uint32
	// stopped is set once Stop closed the camera.
	stopped bool
}

// Entity returns the player's primary point_camera entity handle.
func (c *EntityCamera) Entity() uint32 {
	return c.entity
}

// OpenEntityCamera gives player's living hero a per-player 6-DOF point_camera
// view, through Player.OpenEntityCamera, that preserves full 360-degree roll
// and over-the-top pitch loops while keeping the player on their living hero.
// The server sends the player what is visible from the camera rather than
// from the hero. A player has one entity camera: opening another moves it,
// and Stop closes whichever is open. While the camera is active the stock
// client skips its third-person look polling, so mouse and right-stick look
// do not update view angles.
func OpenEntityCamera(player Player, opts EntityCameraOptions) (*EntityCamera, error) {
	// Zero options take the host's defaults.
	var fov, zNear, zFar *float32
	if opts.FOV != 0 {
		fov = &opts.FOV
	}
	if opts.ZNear != 0 {
		zNear = &opts.ZNear
	}
	if opts.ZFar != 0 {
		zFar = &opts.ZFar
	}
	entity, err := player.OpenEntityCamera(&opts.Position, &opts.Facing, fov, zNear, zFar,
		&opts.Smooth, &opts.KeepControls)
	if err != nil {
		return nil, err
	}
	return &EntityCamera{player: player, entity: entity}, nil
}

// Move places the camera at position and facing, preserving full roll.
func (c *EntityCamera) Move(position Vector, facing Angles) error {
	if c.stopped {
		return errors.New("entity camera is stopped")
	}
	return c.player.MoveEntityCamera(&position, &facing, nil)
}

// SetFOV updates the camera's horizontal field of view in degrees.
func (c *EntityCamera) SetFOV(fov float32) error {
	if c.stopped {
		return errors.New("entity camera is stopped")
	}
	return c.player.MoveEntityCamera(nil, nil, &fov)
}

// Stop closes the camera and returns the player to their hero.
func (c *EntityCamera) Stop() error {
	if c.stopped {
		return nil
	}
	c.stopped = true
	return c.player.Unwatch()
}
