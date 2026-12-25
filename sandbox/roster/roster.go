// Package roster seats the players of a sandbox session, a stand-in human and
// the bots its mods add, each with the stand-in pawn that the player and
// movement host calls read and place. It has no game behind it: a pawn stands
// where it is put and keeps the health it has.
package roster

import (
	"iter"
	"strconv"

	"github.com/paralin/modlock/sandbox/hostcall"
	"github.com/paralin/modlock/src/geometry"
	"github.com/paralin/modlock/src/wasm/movement"
	"github.com/paralin/modlock/src/wasm/players"
)

// maxSlots is the number of slots a roster seats, the human's included.
const maxSlots = 16

// firstBotSlot is the first slot AddBot may give; slot 0 is the human's.
const firstBotSlot = 1

// firstPawn is the first stand-in pawn's handle, so a missing pawn stays 0.
const firstPawn = 1000

// maxHealth is the health a stand-in pawn spawns with.
const maxHealth int32 = 100

// maxStamina is the stamina a stand-in pawn spawns with.
const maxStamina float32 = 3

// eyeHeight is how far above a stand-in pawn's feet its view starts.
const eyeHeight = 64

// Roster is one session's seats. It is not safe for concurrent use.
type Roster struct {
	// seats holds each occupied slot, or nil for an empty one.
	seats [maxSlots]*seat
	// generations is the last generation each slot handed out, so a slot a
	// new bot reuses gets a new one.
	generations [maxSlots]uint32
	// watched marks the slots WatchMovement turned on.
	watched [maxSlots]bool
	// nextPawn is the next stand-in pawn's handle.
	nextPawn uint32
	// revision counts changes to who is seated, so a Listener hears each once.
	revision uint64
}

// seat is one occupied slot, with the state its stand-in pawn is built from.
type seat struct {
	// conn is how Players lists this slot.
	conn *players.Connection
	// pawn is the slot's stand-in pawn, or nil while they spectate.
	pawn *players.Pawn
	// addedBy is the slug of the mod that called AddBot; empty for the human.
	addedBy string
	// hero is the hero SelectHero or AddBot gave, kept across spectate; 0
	// before the human picks one.
	hero uint32
	// team is the team AddBot, SelectHero or ChangeTeam gave.
	team int32
	// position is where the stand-in pawn stands, kept across spectate.
	position *geometry.Vec3
}

// New returns a roster that seats human in slot 0. Their pawn is the game's
// placeholder until SelectHero gives them a hero.
func New(human *players.Connection) *Roster {
	// Give the human the first seat, pawn and revision.
	r := &Roster{nextPawn: firstPawn, revision: 1}
	seated := &seat{conn: human, position: &geometry.Vec3{}}
	seated.pawn = r.newPawn(seated)
	r.seats[0] = seated
	r.generations[0] = human.GetGeneration()
	return r
}

// Movement returns a sample of each watched, living stand-in pawn, in slot
// order, as a Frame carries them.
func (r *Roster) Movement() []*movement.MovementSample {
	var samples []*movement.MovementSample
	for slot, occupied := range r.occupied() {
		pawn := occupied.pawn
		if !r.watched[slot] || pawn.GetHealth() <= 0 {
			continue
		}
		samples = append(samples, &movement.MovementSample{
			Player:   slot,
			Pawn:     pawn.GetEntity(),
			Position: hostcall.Vec3(pawn.GetPosition()),
			Velocity: hostcall.Vec3(pawn.GetVelocity()),
			Grounded: true,
		})
	}
	return samples
}

// Taken is the bots Take removed, which Restore can put back.
type Taken []*seat

// Take removes the bots the mod slug added, as the host clears an unloading
// mod, and returns them.
func (r *Roster) Take(slug string) Taken {
	var taken Taken
	for slot, occupied := range r.occupied() {
		if occupied.addedBy == slug {
			taken = append(taken, occupied)
			r.remove(slot)
		}
	}
	return taken
}

// Restore puts back the bots Take removed, in the slots they had. The caller
// takes back any bots the same mod added since, so the slots are free.
func (r *Roster) Restore(taken Taken) {
	for _, occupied := range taken {
		r.seats[occupied.conn.GetPlayer()] = occupied
		r.revision++
	}
}

// connections lists the connection in every occupied seat, human first.
func (r *Roster) connections() []*players.Connection {
	var list []*players.Connection
	for _, occupied := range r.occupied() {
		list = append(list, occupied.conn)
	}
	return list
}

// occupied yields each occupied seat with its slot, in slot order.
func (r *Roster) occupied() iter.Seq2[int32, *seat] {
	return func(yield func(int32, *seat) bool) {
		for slot, occupied := range r.seats {
			if occupied != nil && !yield(int32(slot), occupied) {
				return
			}
		}
	}
}

// add seats a bot in the lowest free bot slot under that slot's next
// generation, names it after the slot when it has no name, and gives it a pawn.
// It returns the slot, or false when every slot is taken.
func (r *Roster) add(bot *seat) (int32, bool) {
	// Find the slot.
	slot := int32(firstBotSlot)
	for slot < maxSlots && r.seats[slot] != nil {
		slot++
	}
	if slot == maxSlots {
		return 0, false
	}

	// Take the slot's next generation, skipping 0, which names no
	// connection.
	r.generations[slot]++
	if r.generations[slot] == 0 {
		r.generations[slot] = 1
	}

	// Seat the bot.
	bot.conn.Player, bot.conn.Generation = slot, r.generations[slot]
	if bot.conn.Name == "" {
		bot.conn.Name = "Bot " + strconv.Itoa(int(slot))
	}
	bot.pawn = r.newPawn(bot)
	r.seats[slot] = bot
	r.revision++
	return slot, true
}

// remove empties slot.
func (r *Roster) remove(slot int32) {
	r.seats[slot] = nil
	r.revision++
}

// newPawn builds a full-health stand-in pawn from the seat's hero, team and
// position, under a new handle.
func (r *Roster) newPawn(occupied *seat) *players.Pawn {
	handle := r.nextPawn
	r.nextPawn++
	return &players.Pawn{
		Entity:       handle,
		Hero:         occupied.hero,
		Team:         occupied.team,
		Health:       maxHealth,
		MaxHealth:    maxHealth,
		Position:     hostcall.Vec3(occupied.position),
		EyeAngles:    &geometry.EulerAngles{},
		CameraAngles: &geometry.EulerAngles{},
		Stamina:      new(maxStamina),
		MaxStamina:   new(maxStamina),
		Generation:   occupied.conn.GetGeneration(),
		EyePosition:  eyePosition(occupied.position),
		Velocity:     &geometry.Vec3{},
	}
}

// eyePosition is where a stand-in pawn standing at origin sees from.
func eyePosition(origin *geometry.Vec3) *geometry.Vec3 {
	return &geometry.Vec3{X: origin.GetX(), Y: origin.GetY(), Z: origin.GetZ() + eyeHeight}
}
