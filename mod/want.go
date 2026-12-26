package mod

import "time"

// AnyHero keeps the member's current hero or assigns a random released hero.
const AnyHero = "any"

// FreeHero leaves the member's hero to the player and the game, without
// assigning a random hero if they stand on a team without one.
const FreeHero = "free"

// Want specifies the desired hero, team, and respawn state for a member;
// zero-value fields are unconstrained.
type Want struct {
	// Hero assigns the member's hero by display name ("Calico"), internal name
	// ("hero_nano"), numeric ID (int/uint32), AnyHero, or FreeHero. Nil leaves
	// the hero unconstrained, except a human who stands on a team without one
	// then gets a random hero.
	Hero any
	// Team is the team, 2 or 3, to seat the member on. Without one a member
	// keeps their hero's team, or else joins the side with fewer heroes.
	Team int32
	// Respawn is how long a fallen hero waits before Cast asks for it back.
	// Zero leaves a fallen hero to the game.
	Respawn time.Duration
}
