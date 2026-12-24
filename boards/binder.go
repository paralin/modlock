package boards

import (
	"crypto/rand"
	"encoding/hex"
	"sync"

	scorespb "github.com/paralin/modlock/src/wasm/scores"
	"github.com/pkg/errors"
)

// Binder issues the proofs a host gives a mod for the connections it
// serves, and checks them when the mod reports. A proof stays valid after
// its player leaves, so a mod can report a departed player's score. It
// implements Seats. It is safe for concurrent use.
type Binder struct {
	// Seat names each slot's live player.
	Seat Seat

	// mtx guards issued.
	mtx sync.Mutex
	// issued holds the proof of each bound connection.
	issued map[connection]string
}

// connection is one player's connection to one slot.
type connection struct {
	// slot is the slot the player holds.
	slot int32
	// steamID is the player.
	steamID uint64
	// generation tells the slot's connections apart.
	generation uint32
}

// connectionOf returns the connection conn names, without its proof.
func connectionOf(conn *scorespb.ScoreConnection) connection {
	return connection{slot: conn.GetSlot(), steamID: conn.GetSteamId(), generation: conn.GetGeneration()}
}

// Bind returns conn with its proof when its player holds its slot on that
// generation, and an error otherwise. Binding a connection again returns
// the same proof.
func (b *Binder) Bind(conn *scorespb.ScoreConnection) (*scorespb.ScoreConnection, error) {
	// Bind only a player who holds the slot now.
	if !b.Seat.Holds(conn, conn.GetSlot()) {
		return nil, errors.New("this host does not serve the score connection")
	}

	// Issue its proof once.
	b.mtx.Lock()
	defer b.mtx.Unlock()
	key := connectionOf(conn)
	proof, ok := b.issued[key]
	if !ok {
		var random [32]byte
		_, _ = rand.Read(random[:])
		proof = hex.EncodeToString(random[:])
		if b.issued == nil {
			b.issued = map[connection]string{}
		}
		b.issued[key] = proof
	}
	return &scorespb.ScoreConnection{Slot: key.slot, SteamId: key.steamID, Generation: key.generation, Proof: proof}, nil
}

// Bound reports whether the Binder issued conn's proof for slot.
func (b *Binder) Bound(conn *scorespb.ScoreConnection, slot int32) bool {
	// A connection without a proof was never bound.
	if conn.GetSlot() != slot || conn.GetProof() == "" {
		return false
	}
	b.mtx.Lock()
	defer b.mtx.Unlock()
	return b.issued[connectionOf(conn)] == conn.GetProof()
}

// Live reports whether conn names the player who holds slot now.
func (b *Binder) Live(conn *scorespb.ScoreConnection, slot int32) bool {
	return b.Seat.Holds(conn, slot)
}

// _ is a type assertion.
var _ Seats = (*Binder)(nil)
