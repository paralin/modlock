package boards

import scorespb "github.com/paralin/modlock/src/wasm/scores"

// Seats checks the connections a scores call names. Answer refuses a call
// whose player, teammate or participant fails its check.
type Seats interface {
	// Bound reports whether the host bound connection for the mod while it
	// served the player in slot. Reports and matches carry bound connections,
	// so a mod can report a player who has since left.
	Bound(connection *scorespb.ScoreConnection, slot int32) bool
	// Live reports whether connection still holds slot. A read names the
	// viewer's live connection, with no proof.
	Live(connection *scorespb.ScoreConnection, slot int32) bool
}

// trusted passes every connection, for a host that checked them already.
type trusted struct{}

// Bound passes every bound connection.
func (trusted) Bound(*scorespb.ScoreConnection, int32) bool { return true }

// Live passes every live connection.
func (trusted) Live(*scorespb.ScoreConnection, int32) bool { return true }

// Seat names the player who holds slot now, with the slot's generation, and
// ok false when no human holds it.
type Seat func(slot int32) (steamID uint64, generation uint32, ok bool)

// Holds reports whether connection names the player who holds slot now.
func (seat Seat) Holds(connection *scorespb.ScoreConnection, slot int32) bool {
	if connection == nil || connection.GetSlot() != slot {
		return false
	}
	steamID, generation, ok := seat(slot)
	return ok && steamID != 0 && steamID == connection.GetSteamId() && generation == connection.GetGeneration()
}

// _ is a type assertion.
var _ Seats = trusted{}
