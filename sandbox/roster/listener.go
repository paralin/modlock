package roster

import (
	"github.com/paralin/modlock/sandbox/hostcall"
	"github.com/paralin/modlock/src/wasm/players"
)

// Listener is what one mod instance has heard of a roster. A new instance
// starts with an empty one and so hears every player join.
type Listener struct {
	// heard is the player in each slot as PlayerJoined last named them.
	heard [maxSlots]*players.Connection
	// seen is the roster revision last reported.
	seen uint64
}

// Report tells a mod instance of a roster it has not seen: PlayersChanged with
// every seat, then, when joins is set, PlayerLeft for each player it heard join
// who is gone and PlayerJoined for each it has not heard. A handler may itself
// seat or remove a bot, which changes the roster for the next report.
func (r *Roster) Report(to *Listener, joins bool, deliver func(method string, event hostcall.Message)) {
	// Skip a roster the instance already saw.
	if to.seen == r.revision {
		return
	}
	to.seen = r.revision
	deliver("PlayersChanged", &players.PlayersChangedEvent{Players: r.connections()})
	if !joins {
		return
	}

	// Report who left before who joined, so a reused slot reads in order.
	for slot, heard := range to.heard {
		occupied := r.seats[slot]
		if heard != nil && (occupied == nil || occupied.conn.GetGeneration() != heard.GetGeneration()) {
			deliver("PlayerLeft", &players.PlayerLeftEvent{Connection: heard, Disconnected: true})
			to.heard[slot] = nil
		}
	}
	for slot, occupied := range r.occupied() {
		if to.heard[slot] == nil {
			to.heard[slot] = occupied.conn
			deliver("PlayerJoined", &players.PlayerJoinedEvent{Connection: occupied.conn})
		}
	}
}
