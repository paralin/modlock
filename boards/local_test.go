package boards

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	scorespb "github.com/paralin/modlock/src/wasm/scores"
)

// playerA, playerB and playerC are the Steam IDs the tests rank.
const playerA, playerB, playerC = 76561197960265729, 76561197960265730, 76561197960265731

// session is a Local at a fixed time.
type session struct {
	*Local
	t   *testing.T
	now time.Time
}

// newSession starts an empty session on a Wednesday.
func newSession(t *testing.T) *session {
	return &session{Local: NewLocal(), t: t, now: time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)}
}

// ranks returns a board that ranks values in order by keep.
func ranks(name string, order scorespb.Board_Order, keep scorespb.Board_Keep) *scorespb.Board {
	return &scorespb.Board{Name: name, Order: order, Keep: keep}
}

// record ranks entries under key and returns why the board held any back,
// failing the test on a refusal.
func (s *session) record(board *scorespb.Board, key string, entries ...Entry) string {
	s.t.Helper()
	held, err := s.Record(Submission{Board: board, Key: key, Entries: entries}, s.now)
	if err != nil {
		s.t.Fatalf("%s %s refused: %v", board.GetName(), key, err)
	}
	return held
}

// want fails the test unless board ranks values in window, best first.
func (s *session) want(board *scorespb.Board, window scorespb.Window, values ...int64) {
	s.t.Helper()
	var got []int64
	for _, row := range s.page(board, &scorespb.BoardQuery{Window: window, Limit: pageRows}, 0).GetRows() {
		got = append(got, row.GetValue())
	}
	if !slices.Equal(got, values) {
		s.t.Fatalf("%s %s = %v, want %v", board.GetName(), window, got, values)
	}
}

// page reads a page as viewer, naming each player by Steam ID.
func (s *session) page(board *scorespb.Board, query *scorespb.BoardQuery, viewer uint64) *scorespb.BoardPage {
	return s.Page(board, query, viewer, func(id uint64) string { return strconv.FormatUint(id, 10) }, s.now)
}

// TestLocalKeepsBest keeps an entrant's better value, then its lower
// tiebreak, and ranks values in the board's order.
func TestLocalKeepsBest(t *testing.T) {
	// The lower time wins, then the lower tiebreak.
	s := newSession(t)
	best := ranks("best", scorespb.Board_ORDER_ASCENDING, scorespb.Board_KEEP_BEST)
	s.record(best, "1", Entry{SteamID: playerA, Value: 500, Tiebreak: 2})
	s.record(best, "2", Entry{SteamID: playerA, Value: 500, Tiebreak: 1})
	s.record(best, "3", Entry{SteamID: playerA, Value: 700})
	s.record(best, "4", Entry{SteamID: playerB, Value: 400})
	s.want(best, 0, 400, 500)
	row := s.page(best, &scorespb.BoardQuery{}, playerA).GetPlayer()
	if row.GetTiebreak() != 1 || row.GetCount() != 3 {
		t.Fatalf("kept %v, want tiebreak 1 of 3 scores", row)
	}

	// A descending board ranks the higher value first.
	high := ranks("high", scorespb.Board_ORDER_DESCENDING, scorespb.Board_KEEP_BEST)
	s.record(high, "1", Entry{SteamID: playerA, Value: 5}, Entry{SteamID: playerB, Value: 9}, Entry{SteamID: playerC, Value: 7})
	s.want(high, 0, 9, 7, 5)
}

// TestLocalFolds checks the rules that fold scores together: a sum
// saturates, a count counts, and the latest ignores an earlier score.
func TestLocalFolds(t *testing.T) {
	// A sum stops at the largest score either side of zero.
	s := newSession(t)
	sum := ranks("sum", scorespb.Board_ORDER_DESCENDING, scorespb.Board_KEEP_SUM)
	s.record(sum, "1", Entry{SteamID: playerA, Value: MaxScoreValue}, Entry{SteamID: playerB, Value: -MaxScoreValue})
	s.record(sum, "2", Entry{SteamID: playerA, Value: 5}, Entry{SteamID: playerB, Value: -5}, Entry{SteamID: playerC, Value: 1})
	s.want(sum, 0, MaxScoreValue, 1, -MaxScoreValue)

	// A count ignores the value.
	count := ranks("count", scorespb.Board_ORDER_DESCENDING, scorespb.Board_KEEP_COUNT)
	s.record(count, "1", Entry{SteamID: playerA, Value: 90})
	s.record(count, "2", Entry{SteamID: playerA, Value: 90})
	s.want(count, 0, 2)

	// The latest goes by when a score was earned, not when it arrived.
	latest := ranks("latest", scorespb.Board_ORDER_DESCENDING, scorespb.Board_KEEP_LATEST)
	s.record(latest, "1", Entry{SteamID: playerA, Value: 3})
	earlier := Submission{Board: latest, Key: "2", Earned: s.now.Add(-time.Minute).UnixMilli(), Entries: []Entry{{SteamID: playerA, Value: 8}}}
	if _, err := s.Record(earlier, s.now); err != nil {
		t.Fatal(err)
	}
	s.want(latest, 0, 3)
	s.record(latest, "3", Entry{SteamID: playerA, Value: 1})
	s.want(latest, 0, 1)
}

// TestLocalReceipts checks that a resent submission changes nothing, in any
// entry order, and that a different one under its key is refused.
func TestLocalReceipts(t *testing.T) {
	// Resend a match with its players in another order.
	s := newSession(t)
	count := ranks("count", scorespb.Board_ORDER_DESCENDING, scorespb.Board_KEEP_COUNT)
	a, b := Entry{SteamID: playerA, Value: 90}, Entry{SteamID: playerB, Value: 80}
	s.record(count, "1", a, b)
	s.record(count, "1", b, a)
	s.want(count, 0, 1, 1)

	// Refuse the key for another score.
	if _, err := s.Record(Submission{Board: count, Key: "1", Entries: []Entry{{SteamID: playerA, Value: 91}}}, s.now); err == nil {
		t.Fatal("a different submission under a used key was accepted")
	}
	s.want(count, 0, 1, 1)
}

// TestLocalHolds holds back each value outside the board's range, and ranks
// the others of its submission.
func TestLocalHolds(t *testing.T) {
	s := newSession(t)
	ranged := ranks("ranged", scorespb.Board_ORDER_ASCENDING, scorespb.Board_KEEP_BEST)
	ranged.Lowest, ranged.Highest = new(int64(10)), new(int64(100))
	held := s.record(ranged, "1", Entry{SteamID: playerA, Value: 5}, Entry{SteamID: playerB, Value: 50}, Entry{SteamID: playerC, Value: 101})
	if want := "5 is below the board's lowest, 10; 101 is above the board's highest, 100"; held != want {
		t.Fatalf("held %q, want %q", held, want)
	}
	s.want(ranged, 0, 50)
}

// TestLocalRefuses refuses a whole submission that cannot rank, with the
// reason, and leaves its key free.
func TestLocalRefuses(t *testing.T) {
	// Break one valid submission in each way.
	s := newSession(t)
	best := ranks("best", scorespb.Board_ORDER_ASCENDING, scorespb.Board_KEEP_BEST)
	pairs := ranks("pairs", scorespb.Board_ORDER_ASCENDING, scorespb.Board_KEEP_BEST)
	pairs.TeamSize = 2
	pair := func(members ...uint64) func(*Submission) {
		return func(sub *Submission) {
			sub.Board, sub.Entries = pairs, []Entry{{SteamID: playerA, Members: members}}
		}
	}
	for name, test := range map[string]struct {
		change func(*Submission)
		want   string
	}{
		"rating":          {func(sub *Submission) { sub.Board = duel() }, "ranks match ratings"},
		"stale":           {func(sub *Submission) { sub.Earned = s.now.Add(-2 * EarnedGrace).UnixMilli() }, "does not rank"},
		"partition":       {func(sub *Submission) { sub.Partition = map[string]string{"course": "mesa"} }, "takes 0 partition values"},
		"no key":          {func(sub *Submission) { sub.Key = "" }, "needs a receipt key"},
		"evidence":        {func(sub *Submission) { sub.Evidence = strings.Repeat("e", MaxEvidenceBytes+1) }, "evidence is at most"},
		"no entries":      {func(sub *Submission) { sub.Entries = nil }, "one to 64 players"},
		"too many":        {func(sub *Submission) { sub.Entries = make([]Entry, MaxReportScores+1) }, "one to 64 players"},
		"no player":       {func(sub *Submission) { sub.Entries[0].SteamID = 0 }, "needs a player"},
		"player twice":    {func(sub *Submission) { sub.Entries = append(sub.Entries, sub.Entries[0]) }, "a player twice"},
		"too large":       {func(sub *Submission) { sub.Entries[0].Value = MaxScoreValue + 1 }, "either side of zero"},
		"too small":       {func(sub *Submission) { sub.Entries[0].Value = -MaxScoreValue - 1 }, "either side of zero"},
		"team":            {func(sub *Submission) { sub.Entries[0].Members = []uint64{playerA, playerB} }, "takes no teammates"},
		"pair of one":     {pair(playerA), "teams of 2 different players"},
		"pair of itself":  {pair(playerA, playerA), "teams of 2 different players"},
		"pair and copy":   {pair(playerA, playerA, playerB), "teams of 2 different players"},
		"another's pair":  {pair(playerB, playerC), "teams of 2 different players"},
		"pair and nobody": {pair(0, playerA), "teams of 2 different players"},
	} {
		sub := Submission{Board: best, Key: "1", Entries: []Entry{{SteamID: playerA, Value: 1}}}
		test.change(&sub)
		if _, err := s.Record(sub, s.now); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: got %v, want %q", name, err, test.want)
		}
	}

	// The key still ranks a valid submission.
	s.record(best, "1", Entry{SteamID: playerA, Value: 1})
	s.want(best, 0, 1)
}

// TestLocalWindows checks that a board ranks a score in each window it keeps,
// starts a window over when it closes, and reads no other window.
func TestLocalWindows(t *testing.T) {
	// Rank a score today and this week.
	s := newSession(t)
	board := ranks("windows", scorespb.Board_ORDER_ASCENDING, scorespb.Board_KEEP_BEST)
	board.Windows = []scorespb.Window{scorespb.Window_WINDOW_DAY, scorespb.Window_WINDOW_WEEK}
	s.record(board, "1", Entry{SteamID: playerA, Value: 1})
	s.want(board, scorespb.Window_WINDOW_DAY, 1)
	s.want(board, scorespb.Window_WINDOW_WEEK, 1)
	s.want(board, scorespb.Window_WINDOW_UNKNOWN)

	// Sunday still belongs to the week, and Monday starts the next one.
	s.now = time.Date(2026, 12, 6, 23, 59, 0, 0, time.UTC)
	s.want(board, scorespb.Window_WINDOW_DAY)
	s.want(board, scorespb.Window_WINDOW_WEEK, 1)
	s.now = time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	s.want(board, scorespb.Window_WINDOW_WEEK)
}

// TestLocalPartitions checks that each partition value ranks apart, and that
// a read which names none takes the first declared one.
func TestLocalPartitions(t *testing.T) {
	// Rank one score on each course.
	s := newSession(t)
	board := trial()
	for i, course := range []string{"canyon", "mesa"} {
		sub := Submission{Board: board, Key: course, Partition: map[string]string{"course": course}, Entries: []Entry{{SteamID: playerA, Value: int64(i + 1)}}}
		if _, err := s.Record(sub, s.now); err != nil {
			t.Fatal(err)
		}
	}

	// Read each course.
	for course, want := range map[string]int64{"": 1, "canyon": 1, "mesa": 2} {
		partition := map[string]string{"course": course}
		if course == "" {
			partition = nil
		}
		rows := s.page(board, &scorespb.BoardQuery{Partition: partition}, 0).GetRows()
		if len(rows) != 1 || rows[0].GetValue() != want {
			t.Errorf("course %q = %v, want %d", course, rows, want)
		}
	}
	if rows := s.page(board, &scorespb.BoardQuery{Partition: map[string]string{"course": "dune"}}, 0).GetRows(); rows != nil {
		t.Errorf("a course the board does not have = %v, want none", rows)
	}
}

// TestLocalPages checks a page's bounds and the viewer's own row, for a
// player and for a team.
func TestLocalPages(t *testing.T) {
	// Rank more players than a page holds, player n in place n.
	s := newSession(t)
	board := ranks("pages", scorespb.Board_ORDER_ASCENDING, scorespb.Board_KEEP_BEST)
	for n := range int64(60) {
		s.record(board, strconv.FormatInt(n, 10), Entry{SteamID: playerA + uint64(n), Value: n + 1})
	}

	// Cut pages at, inside and past the bounds.
	for _, test := range []struct {
		offset, limit uint32
		rows          int
		first         uint32
	}{
		{0, 0, pageDefault, 1},
		{0, 3, 3, 1},
		{0, 1000, pageRows, 1},
		{55, 10, 5, 56},
		{60, 10, 0, 0},
		{1 << 31, 10, 0, 0},
	} {
		page := s.page(board, &scorespb.BoardQuery{Offset: test.offset, Limit: test.limit}, playerC)
		if len(page.GetRows()) != test.rows || test.rows != 0 && page.GetRows()[0].GetRank() != test.first {
			t.Errorf("offset %d limit %d: %d rows, want %d from rank %d", test.offset, test.limit, len(page.GetRows()), test.rows, test.first)
		}
		if page.GetPlayer().GetRank() != 3 {
			t.Errorf("offset %d: viewer's row %v, want rank 3", test.offset, page.GetPlayer())
		}
	}
	if row := s.page(board, &scorespb.BoardQuery{}, playerA+60).GetPlayer(); row.GetRank() != 0 {
		t.Errorf("a viewer who has no score got the row %v", row)
	}

	// A team reads its row under its members, led by the first.
	pairs := ranks("pairs", scorespb.Board_ORDER_DESCENDING, scorespb.Board_KEEP_BEST)
	pairs.TeamSize = 2
	s.record(pairs, "1", Entry{SteamID: playerB, Members: []uint64{playerB, playerA}, Value: 4})
	row := s.page(pairs, &scorespb.BoardQuery{}, TeamEntrant([]uint64{playerA, playerB})).GetPlayer()
	if row.GetSteamId() != playerA || len(row.GetMembers()) != 2 || row.GetName() != strconv.FormatUint(playerA, 10) {
		t.Fatalf("team row = %v, want the first player leading both", row)
	}
}
