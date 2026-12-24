package boards

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/paralin/modlock/src/wasm"
	scorespb "github.com/paralin/modlock/src/wasm/scores"
	"github.com/pkg/errors"
)

// Service names the service mods report scores to and read boards from.
const Service = "scores"

// unplaced is the tiebreak of a match participant with no place, after every
// finishing place.
const unplaced = 1 << 32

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

// check reports whether a call's connection passes for slot.
type check func(connection *scorespb.ScoreConnection, slot int32) bool

// entrants returns the SteamIDs a call on board names, its player first and
// then its teammates, once each one's connection passes and the board takes
// the team. missing and missingTeammate are the errors of a connection that
// does not pass.
func (passes check) entrants(board *scorespb.Board, conn *scorespb.ScoreConnection, player int32,
	teammates []*scorespb.Teammate, missing, missingTeammate string,
) ([]uint64, error) {
	// Resolve the player and each teammate from their connections.
	if !passes(conn, player) {
		return nil, errors.New(missing)
	}
	steamIDs := []uint64{conn.GetSteamId()}
	slots := make([]int32, 0, len(teammates))
	for _, teammate := range teammates {
		if !passes(teammate.GetConnection(), teammate.GetPlayer()) {
			return nil, errors.New(missingTeammate)
		}
		slots = append(slots, teammate.GetPlayer())
		steamIDs = append(steamIDs, teammate.GetConnection().GetSteamId())
	}

	// Check that they are a team the board ranks.
	if err := Teamed(board, player, slots); err != nil {
		return nil, err
	}
	return steamIDs, nil
}

// find returns the board named name that manifest declares, or an error.
func find(manifest *wasm.Manifest, name string) (*scorespb.Board, error) {
	board := Find(manifest, name)
	if board == nil {
		return nil, errors.Errorf("mod.json declares no board %q", name)
	}
	return board, nil
}

// checkKey refuses a key past its bound.
func checkKey(key string) error {
	if len(key) > MaxKeyBytes {
		return errors.Errorf("a score's key is at most %d bytes", MaxKeyBytes)
	}
	return nil
}

// report ranks one player's or team's score.
func report(local *Local, manifest *wasm.Manifest, bound check, payload []byte, now time.Time) ([]byte, string, error) {
	// Decode the report and find its board.
	msg := &scorespb.ScoreReport{}
	if err := msg.UnmarshalVT(payload); err != nil {
		return nil, "", errors.New("the scores Report request is malformed")
	}
	board, err := find(manifest, msg.GetBoard())
	if err != nil {
		return nil, "", err
	}
	if err := checkKey(msg.GetKey()); err != nil {
		return nil, "", err
	}

	// Name the scoring player, and the whole team on a team board.
	steamIDs, err := bound.entrants(board, msg.GetConnection(), msg.GetPlayer(), msg.GetTeammates(),
		"the report needs the connection that earned the score", "the report needs each teammate's connection")
	if err != nil {
		return nil, "", err
	}
	entry := Entry{SteamID: steamIDs[0], Value: msg.GetValue(), Tiebreak: msg.GetTiebreak()}
	if len(steamIDs) > 1 {
		entry.Members = steamIDs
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
	board, err := find(manifest, msg.GetBoard())
	if err != nil {
		return nil, "", err
	}
	if board.GetTeamSize() > 1 {
		return nil, "", errors.Errorf("board %q ranks teams, which report scores, not matches", board.GetName())
	}
	if err := checkKey(msg.GetKey()); err != nil {
		return nil, "", err
	}

	// Rank each placed participant, with the unplaced after every place.
	entries := make([]Entry, 0, len(msg.GetPlaces()))
	var line strings.Builder
	line.WriteString("match " + board.GetName() + describe(msg.GetPartition()) + ":")
	for _, place := range msg.GetPlaces() {
		if !bound(place.GetConnection(), place.GetPlayer()) {
			return nil, "", errors.New("the match needs each participant's connection")
		}
		entries = append(entries, Entry{
			SteamID:  place.GetConnection().GetSteamId(),
			Value:    place.GetValue(),
			Tiebreak: cmp.Or(int64(place.GetPlace()), unplaced),
		})
		line.WriteString(" player " + strconv.Itoa(int(place.GetPlayer())) + " #" + strconv.Itoa(int(place.GetPlace())))
	}
	held, err := local.Record(Submission{
		Board: board, Key: "round/" + msg.GetKey(), Partition: msg.GetPartition(),
		Earned: msg.GetEarnedAtUnixMillis(), Evidence: msg.GetEvidence(), Entries: entries,
	}, now)
	if err != nil {
		return nil, "", err
	}
	return nil, withHeld(line.String(), held), nil
}

// read returns a page of a board, with the asking player's or team's own
// row.
func read(local *Local, manifest *wasm.Manifest, live check, names func(uint64) string, payload []byte, now time.Time) ([]byte, string, error) {
	// Decode the query and find its board.
	query := &scorespb.BoardQuery{}
	if err := query.UnmarshalVT(payload); err != nil {
		return nil, "", errors.New("the scores Read request is malformed")
	}
	board, err := find(manifest, query.GetBoard())
	if err != nil {
		return nil, "", err
	}

	// A viewer reads its own row, and its team's when teammates join it.
	if query.Player == nil && len(query.GetTeammates()) != 0 {
		return nil, "", errors.New("a board read names teammates only beside its player")
	}
	var viewer uint64
	if query.Player != nil {
		steamIDs, err := live.entrants(board, query.GetConnection(), query.GetPlayer(), query.GetTeammates(),
			"the board read needs its viewer's connection", "the board read needs each teammate's connection")
		if err != nil {
			return nil, "", err
		}
		viewer = steamIDs[0]
		if len(steamIDs) > 1 {
			viewer = TeamEntrant(steamIDs)
		}
	}
	reply, err := local.Page(board, query, viewer, names, now).MarshalVT()
	return reply, "", err
}

// describe writes partition values as " [laps=3 track=canyon]", in name
// order, or nothing when there are none.
func describe(partition map[string]string) string {
	// Write each pair in name order.
	if len(partition) == 0 {
		return ""
	}
	parts := make([]string, 0, len(partition))
	for _, name := range slices.Sorted(maps.Keys(partition)) {
		parts = append(parts, name+"="+partition[name])
	}
	return " [" + strings.Join(parts, " ") + "]"
}

// withHeld adds why the board held a score back to line.
func withHeld(line, held string) string {
	if held == "" {
		return line
	}
	return line + " (held: " + held + ")"
}
