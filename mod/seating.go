package mod

import (
	"math"
	"time"
)

// Seating is the hero and team Seat gives one player.
type Seating struct {
	// Hero is the hero's name as players know it or as the game does, such as
	// "haze" or "hero_haze", its id as an int or uint32, or AnyHero for the
	// hero the player has or else a random one. Nil is AnyHero.
	Hero any
	// Team is the team, 2 or 3. Zero keeps the player's hero's team or joins
	// the side with fewer heroes.
	Team int32
}

// wish is what one seated player wants, with the generation of the
// connection it was asked for, so a wish never passes to the next player in
// the slot.
type wish struct {
	// generation is the connection's generation when the mod seated it.
	generation uint32
	// want is the seat with the respawn delay.
	want Want
	// quietUntil is the game clock until which the seat asks for nothing: while
	// a hero just selected may load, or with no end once the player spectates.
	quietUntil float64
}

// seats keeps each player the mod seats on the hero and team it asked for,
// and brings fallen heroes back after the respawn delay, through one Cast it
// runs with the mod's frames.
type seats struct {
	// wishes holds each seated player's wish by slot.
	wishes map[int32]*wish
	// respawn is how long a fallen hero waits, or zero for the game's own
	// time.
	respawn time.Duration
	// cast seats the players, once the mod uses seating.
	cast *Cast[*Connection]
	// clock is the game clock of the cast's last frame.
	clock float64
}

// seating is the mod's seats.
var seating = &seats{wishes: map[int32]*wish{}}

// held returns the wish of the cast's member, or nil when the mod did not
// seat them.
func (s *seats) held(member *Connection) *wish {
	if held := s.wishes[member.GetPlayer()]; held != nil && held.generation == member.GetGeneration() {
		return held
	}
	return nil
}

// start makes the Cast and runs it with the mod's frames. Bots are members,
// so the mod can seat one and the respawn delay brings theirs back too. It
// starts with the first seat or respawn delay, so a mod that uses neither
// pays nothing.
func (s *seats) start() {
	if s.cast != nil {
		return
	}
	s.cast = NewCast(CastOptions[*Connection]{
		Join: func(connection *Connection) *Connection { return connection },
		Leave: func(member *Connection, _ *Connection) {
			if s.held(member) != nil {
				delete(s.wishes, member.GetPlayer())
			}
		},
		WantOf: func(member *Connection) Want {
			if held := s.held(member); held != nil {
				if s.clock < held.quietUntil {
					return Want{Hero: FreeHero}
				}
				return held.want
			}
			// The hero is the player's own, or another Cast's, to pick.
			return Want{Hero: FreeHero, Respawn: s.respawn}
		},
		Bots: BotsJoin,
	})
}

// frame advances the seating Cast on each server frame once started.
func (s *seats) frame(seconds float64) {
	if s.cast != nil {
		s.clock = seconds
		s.cast.Frame(seconds)
	}
}

// seat records what the player behind held wants and starts the Cast.
func (s *seats) seat(held *Connection, want Want) {
	want.Respawn = s.respawn
	s.wishes[held.GetPlayer()] = &wish{generation: held.GetGeneration(), want: want}
	s.start()
}

// of returns the player's wish, or nil when the mod did not seat them or
// seated another connection.
func (s *seats) of(player Player) *wish {
	if s.wishes[player.Slot()] == nil {
		return nil
	}
	connection := player.Connection()
	if connection == nil {
		return nil
	}
	return s.held(connection)
}

// selected keeps a seated player on the hero and team SelectHero just gave
// them, so the last call to name a hero decides it. A part the seat left open
// stays open: AnyHero, or no team. The Cast then waits a second, as it does
// after a selection of its own, before it asks for a hero that has not spawned.
func (s *seats) selected(player Player, hero uint32, team int32) {
	// Change what the seat names.
	held := s.of(player)
	if held == nil {
		return
	}
	if held.want.Hero != AnyHero {
		held.want.Hero = hero
	}
	if held.want.Team != 0 {
		held.want.Team = team
	}
	held.quietUntil = s.clock + 1
}

// spectated leaves a seated player with the spectators Spectate just moved
// them to, until the mod calls Seat or SelectHero for them.
func (s *seats) spectated(player Player) {
	if held := s.of(player); held != nil {
		held.quietUntil = math.Inf(1)
	}
}

// delay sets how long every fallen hero waits and starts the Cast.
func (s *seats) delay(delay time.Duration) {
	s.respawn = delay
	for _, held := range s.wishes {
		held.want.Respawn = delay
	}
	s.start()
}

// Seat gives the player a hero on a team, skipping the game's team and hero
// screens. Call it as the player joins, in an OnPlayerJoin handler.
//
// The hero spawns on a later frame and triggers OnSpawn. The library retries
// the assignment until the player is seated, and reapplies it if the player
// changes hero, so a call made before the game is ready is not lost. Calling
// Seat again replaces the previous assignment, and the assignment clears when
// the player leaves. Returns false if the player slot is empty.
func (p Player) Seat(seat Seating) bool {
	// Find the connection the seat is for.
	held := p.Connection()
	if held == nil {
		return false
	}

	// Without a hero, any hero does.
	hero := seat.Hero
	if hero == nil {
		hero = AnyHero
	}
	seating.seat(held, Want{Hero: hero, Team: seat.Team})
	return true
}

// SetRespawnDelay brings every fallen hero back after delay, in place of the
// game's own respawn time. Zero leaves fallen heroes to the game again.
func SetRespawnDelay(delay time.Duration) {
	seating.delay(delay)
}
