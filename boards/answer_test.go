package boards

import (
	"strings"
	"testing"
	"time"

	"github.com/paralin/modlock/src/wasm"
	scorespb "github.com/paralin/modlock/src/wasm/scores"
)

// answers serves the scores calls of a mod whose first two slots hold
// playerA and playerB.
type answers struct {
	t        *testing.T
	local    *Local
	manifest *wasm.Manifest
	binder   *Binder
	now      time.Time
}

// newAnswers starts a session of a mod with a board of times, one of pairs
// and one of ratings.
func newAnswers(t *testing.T) *answers {
	pairs := ranks("pairs", scorespb.Board_ORDER_DESCENDING, scorespb.Board_KEEP_BEST)
	pairs.TeamSize = 2
	return &answers{
		t:        t,
		local:    NewLocal(),
		manifest: &wasm.Manifest{Boards: []*scorespb.Board{trial(), pairs, duel()}},
		binder: &Binder{Seat: func(slot int32) (uint64, uint32, bool) {
			return playerA + uint64(slot), 7, slot == 0 || slot == 1
		}},
		now: time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC),
	}
}

// bind returns the bound connection of the player in slot.
func (a *answers) bind(slot int32) *scorespb.ScoreConnection {
	a.t.Helper()
	conn, err := a.binder.Bind(live(slot))
	if err != nil {
		a.t.Fatal(err)
	}
	return conn
}

// live returns the live connection of the player in slot, with no proof.
func live(slot int32) *scorespb.ScoreConnection {
	return &scorespb.ScoreConnection{Slot: slot, SteamId: playerA + uint64(slot), Generation: 7}
}

// call answers method with request, naming every player "player".
func (a *answers) call(method string, request interface{ MarshalVT() ([]byte, error) }) ([]byte, string, error) {
	a.t.Helper()
	payload, err := request.MarshalVT()
	if err != nil {
		a.t.Fatal(err)
	}
	return Answer(a.local, a.manifest, a.binder, func(uint64) string { return "player" }, method, payload, a.now)
}

// read answers a Read and decodes its page, failing the test on a refusal.
func (a *answers) read(query *scorespb.BoardQuery) *scorespb.BoardPage {
	a.t.Helper()
	reply, _, err := a.call("Read", query)
	if err != nil {
		a.t.Fatal(err)
	}
	page := &scorespb.BoardPage{}
	if err := page.UnmarshalVT(reply); err != nil {
		a.t.Fatal(err)
	}
	return page
}

// TestAnswerReport ranks a player's and a team's reports, says so for the
// log, and reads each back as its viewer's own row.
func TestAnswerReport(t *testing.T) {
	// Report a time on a course, then a slower one: a player's reports
	// without a key share one receipt, so the second is refused.
	a := newAnswers(t)
	canyon := map[string]string{"course": "canyon"}
	report := &scorespb.ScoreReport{Board: "trial.time", Connection: a.bind(0), Value: 900, Partition: canyon}
	_, line, err := a.call("Report", report)
	if want := "score trial.time [course=canyon]: player 0 900"; err != nil || line != want {
		t.Fatalf("got %q, %v; want %q", line, err, want)
	}
	report.Value = 950
	if _, _, err := a.call("Report", report); err == nil {
		t.Fatal("a second score without a key was accepted")
	}

	// A key makes it another round's.
	report.Key = "round 2"
	if _, _, err := a.call("Report", report); err != nil {
		t.Fatal(err)
	}
	row := a.read(&scorespb.BoardQuery{Board: "trial.time", Partition: canyon, Player: new(int32(0)), Connection: live(0)}).GetPlayer()
	if row.GetValue() != 900 || row.GetCount() != 2 {
		t.Fatalf("own row %v, want the best of 2 scores", row)
	}

	// Either teammate reads the pair's row.
	pair := &scorespb.ScoreReport{
		Board: "pairs", Player: 1, Connection: a.bind(1), Value: 4,
		Teammates: []*scorespb.Teammate{{Player: 0, Connection: a.bind(0)}},
	}
	if _, _, err := a.call("Report", pair); err != nil {
		t.Fatal(err)
	}
	row = a.read(&scorespb.BoardQuery{
		Board: "pairs", Player: new(int32(0)), Connection: live(0),
		Teammates: []*scorespb.Teammate{{Player: 1, Connection: live(1)}},
	}).GetPlayer()
	if row.GetValue() != 4 || len(row.GetMembers()) != 2 {
		t.Fatalf("pair's row %v, want 4 with both members", row)
	}
}

// TestAnswerMatch ranks a match's players on their values, a tie by place
// with the unplaced last, and says why the board holds one back.
func TestAnswerMatch(t *testing.T) {
	a := newAnswers(t)
	board := a.manifest.GetBoards()[0]
	board.Partitions, board.Highest = nil, new(int64(100))
	place := func(slot int32, place uint32, value int64) *scorespb.Place {
		return &scorespb.Place{Player: slot, Connection: a.bind(slot), Place: place, Value: value}
	}

	// Player 1 finished and player 0 did not.
	_, line, err := a.call("Match", &scorespb.MatchReport{Board: "trial.time", Key: "1", Places: []*scorespb.Place{place(0, 0, 60), place(1, 2, 60)}})
	if want := "match trial.time: player 0 #0 player 1 #2"; err != nil || line != want {
		t.Fatalf("got %q, %v; want %q", line, err, want)
	}
	rows := a.read(&scorespb.BoardQuery{Board: "trial.time"}).GetRows()
	if len(rows) != 2 || rows[0].GetSteamId() != playerB || rows[1].GetSteamId() != playerA {
		t.Fatalf("ranked %v, want the placed player first", rows)
	}

	// The line says what the board held back.
	_, line, err = a.call("Match", &scorespb.MatchReport{Board: "trial.time", Key: "2", Places: []*scorespb.Place{place(0, 1, 101)}})
	if want := "match trial.time: player 0 #1 (held: 101 is above the board's highest, 100)"; err != nil || line != want {
		t.Fatalf("got %q, %v; want %q", line, err, want)
	}
}

// TestAnswerRefuses refuses each call it cannot rank or read, with the
// reason.
func TestAnswerRefuses(t *testing.T) {
	// Refuse what names no method or does not decode.
	a := newAnswers(t)
	if _, _, err := a.call("Erase", &scorespb.BoardQuery{}); err == nil || !strings.Contains(err.Error(), "no method Erase") {
		t.Errorf("unknown method: got %v", err)
	}
	for _, method := range []string{"Report", "Match", "Read"} {
		_, _, err := Answer(a.local, a.manifest, nil, nil, method, []byte{0xff}, a.now)
		if err == nil || !strings.Contains(err.Error(), method+" request is malformed") {
			t.Errorf("malformed %s: got %v", method, err)
		}
	}

	// Refuse a board, a key, a player or a team the call may not name.
	long := strings.Repeat("k", MaxKeyBytes+1)
	unbound := []*scorespb.Teammate{{Player: 1, Connection: live(1)}}
	gone := []*scorespb.Teammate{{Player: 2, Connection: live(2)}}
	for _, test := range []struct {
		method  string
		request interface{ MarshalVT() ([]byte, error) }
		want    string
	}{
		{"Report", &scorespb.ScoreReport{Board: "none"}, `declares no board "none"`},
		{"Report", &scorespb.ScoreReport{Board: "pairs", Key: long}, "at most 128 bytes"},
		{"Report", &scorespb.ScoreReport{Board: "pairs", Connection: live(0)}, "connection that earned the score"},
		{"Report", &scorespb.ScoreReport{Board: "pairs", Connection: a.bind(0), Teammates: unbound}, "each teammate's connection"},
		{"Report", &scorespb.ScoreReport{Board: "pairs", Connection: a.bind(0)}, "takes 1 teammates, not 0"},
		{"Report", &scorespb.ScoreReport{Board: "duel", Connection: a.bind(0)}, "ranks match ratings"},
		{"Match", &scorespb.MatchReport{Board: "none"}, `declares no board "none"`},
		{"Match", &scorespb.MatchReport{Board: "pairs"}, "ranks teams, which report scores"},
		{"Match", &scorespb.MatchReport{Board: "duel", Key: long}, "at most 128 bytes"},
		{"Match", &scorespb.MatchReport{Board: "duel", Places: []*scorespb.Place{{Connection: live(0)}}}, "each participant's connection"},
		{"Match", &scorespb.MatchReport{Board: "duel", Places: []*scorespb.Place{{Connection: a.bind(0)}}}, "ranks match ratings"},
		{"Read", &scorespb.BoardQuery{Board: "none"}, `declares no board "none"`},
		{"Read", &scorespb.BoardQuery{Board: "pairs", Teammates: unbound}, "only beside its player"},
		{"Read", &scorespb.BoardQuery{Board: "pairs", Player: new(int32(2)), Connection: live(2)}, "its viewer's connection"},
		{"Read", &scorespb.BoardQuery{Board: "pairs", Player: new(int32(0)), Connection: live(0), Teammates: gone}, "each teammate's connection"},
		{"Read", &scorespb.BoardQuery{Board: "pairs", Player: new(int32(0)), Connection: live(0)}, "takes 1 teammates, not 0"},
	} {
		if _, _, err := a.call(test.method, test.request); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s %v: got %v, want %q", test.method, test.request, err, test.want)
		}
	}
}

// TestAnswerTrusts checks that a host which passes no Seats has checked the
// connections itself, so a report needs no proof.
func TestAnswerTrusts(t *testing.T) {
	a := newAnswers(t)
	payload, err := (&scorespb.ScoreReport{
		Board: "trial.time", Player: 5, Connection: live(5), Value: 1, Partition: map[string]string{"course": "mesa"},
	}).MarshalVT()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := Answer(a.local, a.manifest, nil, nil, "Report", payload, a.now); err != nil {
		t.Fatal(err)
	}
}

// TestBinder checks that a proof belongs to one connection, stays the same
// when bound again, and outlives its player's stay.
func TestBinder(t *testing.T) {
	// Bind the player in slot 3.
	seated := true
	binder := &Binder{Seat: func(slot int32) (uint64, uint32, bool) { return playerA, 7, seated && slot == 3 }}
	conn := &scorespb.ScoreConnection{Slot: 3, SteamId: playerA, Generation: 7}
	bound, err := binder.Bind(conn)
	if err != nil {
		t.Fatal(err)
	}
	again, err := binder.Bind(conn)
	if err != nil || again.GetProof() != bound.GetProof() || bound.GetProof() == "" {
		t.Fatalf("bound again as %v, %v; want the proof of %v", again, err, bound)
	}

	// Another player, generation, slot or proof is not that connection.
	for name, change := range map[string]func(*scorespb.ScoreConnection){
		"player":     func(c *scorespb.ScoreConnection) { c.SteamId = playerB },
		"generation": func(c *scorespb.ScoreConnection) { c.Generation = 8 },
		"slot":       func(c *scorespb.ScoreConnection) { c.Slot = 4 },
		"proof":      func(c *scorespb.ScoreConnection) { c.Proof = "forged" },
		"no proof":   func(c *scorespb.ScoreConnection) { c.Proof = "" },
	} {
		other := bound.CloneVT()
		change(other)
		if binder.Bound(other, 3) {
			t.Errorf("another %s passed as bound", name)
		}
	}
	if binder.Bound(nil, 3) || binder.Live(nil, 3) {
		t.Error("no connection passed")
	}

	// The proof still reports after the player leaves, who is live no more
	// and cannot be bound.
	seated = false
	if !binder.Bound(bound, 3) || binder.Live(bound, 3) {
		t.Error("a departed player must stay bound and not live")
	}
	if _, err := binder.Bind(conn); err == nil {
		t.Error("bound a player who left")
	}
}
