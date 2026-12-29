package boards

import (
	"crypto/rand"
	"encoding/hex"
	"maps"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/paralin/modlock/src/wasm"
	scorespb "github.com/paralin/modlock/src/wasm/scores"
	"github.com/pkg/errors"
)

// Service names the service mods report scores to and read boards from.
const Service = "scores"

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

// Answer answers one call to the scores service for the mod manifest
// describes, from local: Report and Match rank their scores, and Read
// returns a page. seats checks each connection the call names; nil trusts
// a host that checked them before passing the call on. names gives each
// player's name. Besides the reply it returns a line that says what a
// report ranked, or why the board held it back, for the session's log.
func Answer(local *Local, manifest *wasm.Manifest, seats Seats, names func(uint64) string, method string, payload []byte, now time.Time) ([]byte, string, error) {
	if seats == nil {
		seats = trusted{}
	}
	switch method {
	case "Report":
		return report(local, manifest, seats.Bound, payload, now)
	case "Match":
		return match(local, manifest, seats.Bound, payload, now)
	case "Read":
		return read(local, manifest, seats.Live, names, payload, now)
	}
	return nil, "", errors.New("the scores service has no method " + method)
}

// trusted passes every connection, for a host that checked them already.
type trusted struct{}

// Bound passes every bound connection.
func (trusted) Bound(*scorespb.ScoreConnection, int32) bool { return true }

// Live passes every live connection.
func (trusted) Live(*scorespb.ScoreConnection, int32) bool { return true }

// check reports whether a call's connection passes for slot.
type check func(connection *scorespb.ScoreConnection, slot int32) bool

// report ranks one player's or team's score.
func report(local *Local, manifest *wasm.Manifest, bound check, payload []byte, now time.Time) ([]byte, string, error) {
	// Decode the report and find its board.
	msg := &scorespb.ScoreReport{}
	if err := msg.UnmarshalVT(payload); err != nil {
		return nil, "", errors.New("the scores Report request is malformed")
	}
	board := Find(manifest, msg.GetBoard())
	if board == nil {
		return nil, "", errors.Errorf("mod.json declares no board %q", msg.GetBoard())
	}
	if len(msg.GetKey()) > MaxKeyBytes {
		return nil, "", errors.Errorf("a score's key is at most %d bytes", MaxKeyBytes)
	}

	// Resolve the player and each teammate from the connections bound to
	// their slots.
	if !bound(msg.GetConnection(), msg.GetPlayer()) {
		return nil, "", errors.New("the report needs the connection that earned the score")
	}
	entry := Entry{SteamID: msg.GetConnection().GetSteamId(), Value: msg.GetValue(), Tiebreak: msg.GetTiebreak()}
	slots := make([]int32, 0, len(msg.GetTeammates()))
	for _, teammate := range msg.GetTeammates() {
		if !bound(teammate.GetConnection(), teammate.GetPlayer()) {
			return nil, "", errors.New("the report needs each teammate's connection")
		}
		slots = append(slots, teammate.GetPlayer())
		entry.Members = append(entry.Members, teammate.GetConnection().GetSteamId())
	}
	if err := Teamed(board, msg.GetPlayer(), slots); err != nil {
		return nil, "", err
	}
	if len(entry.Members) != 0 {
		entry.Members = append(entry.Members, entry.SteamID)
	}

	// An unkeyed report is its player's own round; a keyed one is shared.
	key := "round/" + msg.GetKey()
	if msg.GetKey() == "" {
		key = "player/" + strconv.FormatUint(entry.SteamID, 10)
	}
	held, err := local.Record(Submission{
		Board: board, Key: key, Partition: msg.GetPartition(),
		Earned: msg.GetEarnedAtUnixMillis(), Evidence: msg.GetEvidence(), Entries: []Entry{entry},
	}, now)
	if err != nil {
		return nil, "", err
	}
	line := "score " + board.GetName() + describe(msg.GetPartition()) + ": player " +
		strconv.Itoa(int(msg.GetPlayer())) + " " + strconv.FormatInt(msg.GetValue(), 10)
	return nil, withHeld(line, held), nil
}

// match ranks a match's places: each place's value is that player's score,
// tied by place.
func match(local *Local, manifest *wasm.Manifest, bound check, payload []byte, now time.Time) ([]byte, string, error) {
	// Decode the match and find its board.
	msg := &scorespb.MatchReport{}
	if err := msg.UnmarshalVT(payload); err != nil {
		return nil, "", errors.New("the scores Match request is malformed")
	}
	board := Find(manifest, msg.GetBoard())
	if board == nil {
		return nil, "", errors.Errorf("mod.json declares no board %q", msg.GetBoard())
	}
	if board.GetTeamSize() > 1 {
		return nil, "", errors.Errorf("board %q ranks teams, which report scores, not matches", board.GetName())
	}
	if len(msg.GetKey()) > MaxKeyBytes {
		return nil, "", errors.Errorf("a score's key is at most %d bytes", MaxKeyBytes)
	}

	// Rank each placed participant, with the unplaced after every place.
	entries := make([]Entry, 0, len(msg.GetPlaces()))
	line := "match " + board.GetName() + describe(msg.GetPartition()) + ":"
	for _, place := range msg.GetPlaces() {
		if !bound(place.GetConnection(), place.GetPlayer()) {
			return nil, "", errors.New("the match needs each participant's connection")
		}
		tiebreak := int64(place.GetPlace())
		if tiebreak == 0 {
			tiebreak = unplaced
		}
		entries = append(entries, Entry{SteamID: place.GetConnection().GetSteamId(), Value: place.GetValue(), Tiebreak: tiebreak})
		line += " player " + strconv.Itoa(int(place.GetPlayer())) + " #" + strconv.Itoa(int(place.GetPlace()))
	}
	held, err := local.Record(Submission{
		Board: board, Key: "round/" + msg.GetKey(), Partition: msg.GetPartition(),
		Earned: msg.GetEarnedAtUnixMillis(), Evidence: msg.GetEvidence(), Entries: entries,
	}, now)
	if err != nil {
		return nil, "", err
	}
	return nil, withHeld(line, held), nil
}

// read returns a page of a board, with the asking player's or team's own
// row.
func read(local *Local, manifest *wasm.Manifest, live check, names func(uint64) string, payload []byte, now time.Time) ([]byte, string, error) {
	// Decode the query and find its board.
	query := &scorespb.BoardQuery{}
	if err := query.UnmarshalVT(payload); err != nil {
		return nil, "", errors.New("the scores Read request is malformed")
	}
	board := Find(manifest, query.GetBoard())
	if board == nil {
		return nil, "", errors.Errorf("mod.json declares no board %q", query.GetBoard())
	}

	// A viewer reads its own row, and its teammates' when they join it.
	if query.Player == nil && len(query.GetTeammates()) != 0 {
		return nil, "", errors.New("a board read names teammates only beside its player")
	}
	var viewer uint64
	if query.Player != nil {
		if !live(query.GetConnection(), query.GetPlayer()) {
			return nil, "", errors.New("the board read needs its viewer's connection")
		}
		viewer = query.GetConnection().GetSteamId()
		slots := make([]int32, 0, len(query.GetTeammates()))
		members := []uint64{viewer}
		for _, teammate := range query.GetTeammates() {
			if !live(teammate.GetConnection(), teammate.GetPlayer()) {
				return nil, "", errors.New("the board read needs each teammate's connection")
			}
			slots = append(slots, teammate.GetPlayer())
			members = append(members, teammate.GetConnection().GetSteamId())
		}
		if err := Teamed(board, query.GetPlayer(), slots); err != nil {
			return nil, "", err
		}
		if len(slots) != 0 {
			viewer = TeamEntrant(members)
		}
	}
	reply, err := local.Page(board, query, viewer, names, now).MarshalVT()
	return reply, "", err
}

// describe writes partition values as " [laps=3 track=canyon]", in name
// order, or nothing when there are none.
func describe(partition map[string]string) string {
	if len(partition) == 0 {
		return ""
	}
	text := ""
	for _, name := range slices.Sorted(maps.Keys(partition)) {
		text += " " + name + "=" + partition[name]
	}
	return " [" + text[1:] + "]"
}

// withHeld adds why the board held a score back to line.
func withHeld(line, held string) string {
	if held == "" {
		return line
	}
	return line + " (held: " + held + ")"
}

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

// Binder issues the proofs a host gives a mod for the connections it
// serves, and checks them when the mod reports. A proof stays valid after
// its player leaves, so a mod can report a departed player's score. It
// implements Seats. It is safe for concurrent use.
type Binder struct {
	// Seat names each slot's live player.
	Seat Seat

	// mu guards issued.
	mu sync.Mutex
	// issued holds the proof of each bound connection.
	issued map[connection]string
}

// connection is one player's connection to one slot.
type connection struct {
	slot       int32
	steamID    uint64
	generation uint32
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
	b.mu.Lock()
	defer b.mu.Unlock()
	key := connection{slot: conn.GetSlot(), steamID: conn.GetSteamId(), generation: conn.GetGeneration()}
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
	if conn == nil || conn.GetSlot() != slot || conn.GetProof() == "" {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.issued[connection{slot: slot, steamID: conn.GetSteamId(), generation: conn.GetGeneration()}] == conn.GetProof()
}

// Live reports whether conn names the player who holds slot now.
func (b *Binder) Live(conn *scorespb.ScoreConnection, slot int32) bool {
	return b.Seat.Holds(conn, slot)
}
