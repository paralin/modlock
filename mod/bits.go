package mod

// Button bits name inputs for BlockInput, WatchInput and Player.Press.
const (
	// ButtonAttack is the primary fire button.
	ButtonAttack uint64 = 1
	// ButtonJump is the jump key, Space by default (IN_MANTLE). Blocking it
	// stops the native jump and mantle; the jumping client still predicts
	// the jump and is corrected.
	ButtonJump uint64 = 1 << 48
	// ButtonCrouch is the crouch key, Ctrl by default.
	ButtonCrouch uint64 = 1 << 2
	// ButtonDash is the dash key, Shift by default (IN_INNATE_1).
	ButtonDash uint64 = 1 << 44
	// ButtonUse is the engine's +use button, which no action in the key
	// settings sends. The client answers the interact key, E by default, itself.
	ButtonUse uint64 = 1 << 5
	// ButtonAltFire is the zoom and alternate fire button, right mouse by
	// default.
	ButtonAltFire uint64 = 1 << 11
	// ButtonReload is the reload key.
	ButtonReload uint64 = 1 << 13
	// ButtonMelee is the light melee key, Q by default.
	ButtonMelee uint64 = 1 << 32
	// ButtonAbility1 is the hero's first ability key.
	ButtonAbility1 uint64 = 1 << 33
	// ButtonAbility2 is the hero's second ability key.
	ButtonAbility2 uint64 = 1 << 34
	// ButtonAbility3 is the hero's third ability key.
	ButtonAbility3 uint64 = 1 << 35
	// ButtonUltimate is the hero's ultimate ability key, the fourth.
	ButtonUltimate uint64 = 1 << 36
	// ButtonItem1 is the hero's first active item key.
	ButtonItem1 uint64 = 1 << 37
	// ButtonItem2 is the hero's second active item key.
	ButtonItem2 uint64 = 1 << 38
	// ButtonItem3 is the hero's third active item key.
	ButtonItem3 uint64 = 1 << 39
	// ButtonItem4 is the hero's fourth active item key.
	ButtonItem4 uint64 = 1 << 40
	// ButtonParry is the melee parry button.
	ButtonParry uint64 = 1 << 42
	// ButtonSpecNext watches the next player. A player's client sends it and the
	// other ButtonSpec buttons in place of the rest while they spectate, with
	// no hero of their own in play.
	ButtonSpecNext uint64 = 1 << 49
	// ButtonSpecPrev watches the previous player.
	ButtonSpecPrev uint64 = 1 << 50
	// ButtonSpecMode changes the camera mode.
	ButtonSpecMode uint64 = 1 << 51
	// ButtonSpecToggleTeam is the jump key while spectating, Space by default.
	ButtonSpecToggleTeam uint64 = 1 << 52
)

// Layer bits name collision layers for Trace.
const (
	// LayerSolid is the world and solid objects, without clips, the sky or
	// foliage.
	LayerSolid uint64 = 1 << 0
	// LayerHitbox is the hit boxes of heroes and units.
	LayerHitbox uint64 = 1 << 1
	// LayerTrigger is invisible volumes that react to touch.
	LayerTrigger uint64 = 1 << 2
	// LayerSky is the map's sky.
	LayerSky uint64 = 1 << 3
	// LayerPlayerClip is walls that only stop heroes.
	LayerPlayerClip uint64 = 1 << 4
	// LayerNpcClip is walls for units that are not players, and invisible
	// walls.
	LayerNpcClip uint64 = 1 << 5
	// LayerPlayer is player-controlled heroes.
	LayerPlayer uint64 = 1 << 18
	// LayerNpc is units that are not players.
	LayerNpc uint64 = 1 << 19
	// LayerStaticLevel is every fixed shape of the map. Besides what LayerSolid
	// finds it has foliage and windows, and also the clips and the sky, which
	// stop a line in empty air. Exclude LayerSky, LayerPlayerClip and
	// LayerNpcClip to leave those out.
	LayerStaticLevel uint64 = 1 << 30
	// LayerHero is the bodies of heroes.
	LayerHero uint64 = 1 << 37
	// LayerTrooper is the bodies of troopers.
	LayerTrooper uint64 = 1 << 38
	// LayerBuilding is the bodies of buildings.
	LayerBuilding uint64 = 1 << 40
)
