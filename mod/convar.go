package mod

import (
	"math"
	"strconv"
	"time"
)

// HideoutHeroConvar is the client console variable that holds the hero a
// player last chose in their hideout, the one the game's hero picker starts
// on.
const HideoutHeroConvar = "citadel_hideout_hero_id"

// convarQueries owns the default module's waiting console variable queries.
type convarQueries struct {
	// pending keeps each query's completion until the client answers.
	pending[func(value string, miss ConvarMiss)]
}

// convars holds the default module's waiting queries.
var convars convarQueries

// ConvarAnswered ends one started query.
func (q *convarQueries) ConvarAnswered(event *ConvarAnsweredEvent) error {
	if done, ok := q.claim(event.GetQuery()); ok {
		done(event.GetValue(), event.GetMiss())
	}
	return nil
}

// QueryConvarLater asks the player's client for the value of its console
// variable name and returns at once. done runs once in a later frame, with
// the value and ConvarMissNone, or with the miss that says why no value
// came. A zero timeout waits the host's longest, 30 seconds.
func (p Player) QueryConvarLater(name string, timeout time.Duration, done func(value string, miss ConvarMiss)) {
	query, err := p.StartConvarQuery(name, uint32(min(max(0, timeout.Milliseconds()), math.MaxUint32)))
	if err != nil {
		After(0, func() { done("", ConvarMissUnavailable) })
		return
	}
	convars.add(query, done)
}

// PreferredHeroLater finds the hero the player last chose in their hideout,
// as the identifier SelectHero takes, and returns at once. done runs once in
// a later frame with the hero, or with ok false when the client gave no hero
// within timeout, so the mod leaves the player to choose. Call it from
// OnPlayerReturn as well as OnPlayerJoin, because a player who reconnects
// returns through OnPlayerReturn. A timeout of zero or less waits 10 seconds.
func (p Player) PreferredHeroLater(timeout time.Duration, done func(hero uint32, ok bool)) {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	p.QueryConvarLater(HideoutHeroConvar, timeout, func(value string, miss ConvarMiss) {
		hero, ok := hideoutHero(value)
		done(hero, ok && miss == ConvarMissNone)
	})
}

// hideoutHero reads a positive hero identifier written in plain decimal.
func hideoutHero(value string) (uint32, bool) {
	hero, err := strconv.ParseUint(value, 10, 32)
	if err != nil || hero == 0 || strconv.FormatUint(hero, 10) != value {
		return 0, false
	}
	return uint32(hero), true
}
