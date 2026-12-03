package boards

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/paralin/modlock/src/wasm"
	scorespb "github.com/paralin/modlock/src/wasm/scores"
)

// TestValidate accepts well formed boards and refuses each malformed
// declaration a mod author could write, then checks a score's partition
// values against the declared ones.
func TestValidate(t *testing.T) {
	// A best time per course, kept all time and each week.
	trial := func() *scorespb.Board {
		return &scorespb.Board{
			Name: "trial.time", Unit: scorespb.Board_UNIT_MILLISECONDS, Order: scorespb.Board_ORDER_ASCENDING,
			Keep: scorespb.Board_KEEP_BEST, Windows: []scorespb.Window{scorespb.Window_WINDOW_ALL_TIME, scorespb.Window_WINDOW_WEEK},
			Partitions: []*scorespb.Partition{{Name: "course", Values: []string{"canyon", "mesa"}}},
		}
	}
	rating := &scorespb.Board{Name: "duel", Unit: scorespb.Board_UNIT_NUMBER, Order: scorespb.Board_ORDER_DESCENDING,
		Keep: scorespb.Board_KEEP_RATING, Rating: scorespb.Board_RATING_ELO}
	if err := Validate(&wasm.Manifest{Boards: []*scorespb.Board{trial(), rating}}); err != nil {
		t.Fatalf("valid boards refused: %v", err)
	}

	// Each change makes the board invalid, with the error naming why.
	for want, change := range map[string]func(*scorespb.Board){
		"name must be":               func(b *scorespb.Board) { b.Name = "9lives" },
		"unit must be":               func(b *scorespb.Board) { b.Unit = scorespb.Board_UNIT_UNKNOWN },
		"order must be":              func(b *scorespb.Board) { b.Order = scorespb.Board_ORDER_UNKNOWN },
		"only KEEP_RATING":           func(b *scorespb.Board) { b.Rating = scorespb.Board_RATING_ELO },
		"rating must be":             func(b *scorespb.Board) { b.Keep = scorespb.Board_KEEP_RATING },
		"twice":                      func(b *scorespb.Board) { b.Windows = append(b.Windows, scorespb.Window_WINDOW_WEEK) },
		"window must be":             func(b *scorespb.Board) { b.Windows = []scorespb.Window{scorespb.Window_WINDOW_UNKNOWN} },
		"lowest is above":            func(b *scorespb.Board) { low, high := int64(9), int64(1); b.Lowest, b.Highest = &low, &high },
		"must be a short":            func(b *scorespb.Board) { b.Partitions[0].Values = []string{"two words"} },
		"partition \"course\" twice": func(b *scorespb.Board) { b.Partitions = append(b.Partitions, b.Partitions[0]) },
		"teamSize must be":           func(b *scorespb.Board) { b.TeamSize = MaxTeamSize + 1 },
	} {
		board := trial()
		change(board)
		err := Validate(&wasm.Manifest{Boards: []*scorespb.Board{board}})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v", want, err)
		}
	}
	if err := Validate(&wasm.Manifest{Boards: []*scorespb.Board{trial(), trial()}}); err == nil {
		t.Error("a board declared twice was accepted")
	}
	teamRating := &scorespb.Board{Name: "duel", Unit: scorespb.Board_UNIT_NUMBER, Order: scorespb.Board_ORDER_DESCENDING,
		Keep: scorespb.Board_KEEP_RATING, Rating: scorespb.Board_RATING_ELO, TeamSize: 2}
	if err := Validate(&wasm.Manifest{Boards: []*scorespb.Board{teamRating}}); err == nil || !strings.Contains(err.Error(), "keep no rating") {
		t.Errorf("a rated team board: got %v", err)
	}

	// A team board takes the team's other players, each once; a board of
	// single players takes none.
	pairs := trial()
	pairs.TeamSize = 2
	if err := Teamed(pairs, 0, []int32{3}); err != nil {
		t.Errorf("a pair refused: %v", err)
	}
	for _, teammates := range [][]int32{nil, {3, 4}, {0}} {
		if Teamed(pairs, 0, teammates) == nil {
			t.Errorf("pair board took teammates %v", teammates)
		}
	}
	if Teamed(trial(), 0, []int32{3}) == nil {
		t.Error("a board of single players took a teammate")
	}
	if err := Teamed(trial(), 0, nil); err != nil {
		t.Errorf("a single player refused: %v", err)
	}

	// A score names one declared value for each partition.
	board := trial()
	if err := Partitioned(board, map[string]string{"course": "mesa"}); err != nil {
		t.Errorf("declared course refused: %v", err)
	}
	for _, values := range []map[string]string{nil, {"course": "dune"}, {"course": "mesa", "lap": "1"}, {"lap": "1"}} {
		if Partitioned(board, values) == nil {
			t.Errorf("partition %v accepted", values)
		}
	}
}

// TestLocal ranks scores as a published board does: each keep rule, a resent
// submission that changes nothing, a reused key that is refused, a value
// outside the board's range that is held, windows, pages and the viewer's
// own row.
func TestLocal(t *testing.T) {
	// Record one score at a fixed time, failing the test on a refusal.
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	local := NewLocal()
	record := func(board *scorespb.Board, key string, entries ...Entry) string {
		t.Helper()
		held, err := local.Record(Submission{Board: board, Key: key, Entries: entries}, now)
		if err != nil {
			t.Fatalf("%s %s refused: %v", board.GetName(), key, err)
		}
		return held
	}
	values := func(board *scorespb.Board, window scorespb.Window) []int64 {
		page := local.Page(board, &scorespb.BoardQuery{Window: window, Limit: 50}, 0, func(uint64) string { return "" }, now)
		var got []int64
		for _, row := range page.GetRows() {
			got = append(got, row.GetValue())
		}
		return got
	}
	board := func(name string, order scorespb.Board_Order, keep scorespb.Board_Keep) *scorespb.Board {
		return &scorespb.Board{Name: name, Order: order, Keep: keep}
	}
	const a, b, c = 76561197960265729, 76561197960265730, 76561197960265731

	// Best keeps the lower time, then the lower tiebreak, and a descending
	// board ranks the higher value first.
	best := board("best", scorespb.Board_ORDER_ASCENDING, scorespb.Board_KEEP_BEST)
	record(best, "1", Entry{SteamID: a, Value: 500, Tiebreak: 2})
	record(best, "2", Entry{SteamID: a, Value: 500, Tiebreak: 1})
	record(best, "3", Entry{SteamID: a, Value: 700})
	record(best, "4", Entry{SteamID: b, Value: 400})
	if got := values(best, 0); !slices.Equal(got, []int64{400, 500}) {
		t.Fatalf("best = %v, want [400 500]", got)
	}
	high := board("high", scorespb.Board_ORDER_DESCENDING, scorespb.Board_KEEP_BEST)
	record(high, "1", Entry{SteamID: a, Value: 5}, Entry{SteamID: b, Value: 9}, Entry{SteamID: c, Value: 7})
	if got := values(high, 0); !slices.Equal(got, []int64{9, 7, 5}) {
		t.Fatalf("high = %v, want [9 7 5]", got)
	}

	// Sum saturates, count counts, and latest ignores an earlier score.
	sum := board("sum", scorespb.Board_ORDER_DESCENDING, scorespb.Board_KEEP_SUM)
	record(sum, "1", Entry{SteamID: a, Value: MaxScoreValue})
	record(sum, "2", Entry{SteamID: a, Value: 5})
	count := board("count", scorespb.Board_ORDER_DESCENDING, scorespb.Board_KEEP_COUNT)
	record(count, "1", Entry{SteamID: a, Value: 90})
	record(count, "2", Entry{SteamID: a, Value: 90})
	if got := values(sum, 0); !slices.Equal(got, []int64{MaxScoreValue}) {
		t.Fatalf("sum = %v, want saturated", got)
	}
	if got := values(count, 0); !slices.Equal(got, []int64{2}) {
		t.Fatalf("count = %v, want [2]", got)
	}
	latest := board("latest", scorespb.Board_ORDER_DESCENDING, scorespb.Board_KEEP_LATEST)
	record(latest, "1", Entry{SteamID: a, Value: 3})
	if _, err := local.Record(Submission{Board: latest, Key: "2", Earned: now.Add(-time.Minute).UnixMilli(), Entries: []Entry{{SteamID: a, Value: 8}}}, now); err != nil {
		t.Fatal(err)
	}
	if got := values(latest, 0); !slices.Equal(got, []int64{3}) {
		t.Fatalf("latest = %v, want the later 3", got)
	}

	// A resent submission changes nothing, and another under its key is
	// refused.
	record(count, "2", Entry{SteamID: a, Value: 90})
	if got := values(count, 0); !slices.Equal(got, []int64{2}) {
		t.Fatalf("count after a resend = %v, want [2]", got)
	}
	if _, err := local.Record(Submission{Board: count, Key: "2", Entries: []Entry{{SteamID: a, Value: 91}}}, now); err == nil {
		t.Fatal("a different submission under a used key was accepted")
	}

	// A value past the board's range is held, and its neighbor ranks.
	ranged := &scorespb.Board{Name: "ranged", Order: scorespb.Board_ORDER_ASCENDING, Keep: scorespb.Board_KEEP_BEST, Lowest: new(int64(10)), Highest: new(int64(100))}
	if held := record(ranged, "1", Entry{SteamID: a, Value: 5}, Entry{SteamID: b, Value: 50}); !strings.Contains(held, "lowest") {
		t.Fatalf("held %q, want the value below lowest", held)
	}
	if got := values(ranged, 0); !slices.Equal(got, []int64{50}) {
		t.Fatalf("ranged = %v, want [50]", got)
	}

	// A rating board, a stale score and a team on a board of single players
	// are refused.
	rating := board("rating", scorespb.Board_ORDER_DESCENDING, scorespb.Board_KEEP_RATING)
	for name, sub := range map[string]Submission{
		"rating": {Board: rating, Key: "1", Entries: []Entry{{SteamID: a}}},
		"stale":  {Board: best, Key: "9", Earned: now.Add(-2 * time.Hour).UnixMilli(), Entries: []Entry{{SteamID: a}}},
		"team":   {Board: best, Key: "8", Entries: []Entry{{SteamID: a, Members: []uint64{a, b}}}},
	} {
		if _, err := local.Record(sub, now); err == nil {
			t.Fatalf("%s submission accepted", name)
		}
	}

	// A day board keeps today's window and reads no other.
	daily := &scorespb.Board{Name: "daily", Order: scorespb.Board_ORDER_ASCENDING, Keep: scorespb.Board_KEEP_BEST,
		Windows: []scorespb.Window{scorespb.Window_WINDOW_DAY}}
	record(daily, "1", Entry{SteamID: a, Value: 1})
	if got := values(daily, scorespb.Window_WINDOW_DAY); !slices.Equal(got, []int64{1}) {
		t.Fatalf("daily = %v, want [1]", got)
	}
	if got := values(daily, 0); got != nil {
		t.Fatalf("daily all time = %v, want none", got)
	}

	// A page past the first row still finds the viewer, and a team reads
	// its row under its members, led by the first.
	page := local.Page(high, &scorespb.BoardQuery{Offset: 1, Limit: 1}, c, func(uint64) string { return "" }, now)
	if len(page.GetRows()) != 1 || page.GetRows()[0].GetSteamId() != c || page.GetPlayer().GetRank() != 2 {
		t.Fatalf("page = %v, want c second", page)
	}
	pairs := &scorespb.Board{Name: "pairs", Order: scorespb.Board_ORDER_DESCENDING, Keep: scorespb.Board_KEEP_BEST, TeamSize: 2}
	record(pairs, "1", Entry{SteamID: b, Members: []uint64{b, a}, Value: 4})
	page = local.Page(pairs, &scorespb.BoardQuery{}, TeamEntrant([]uint64{a, b}), func(id uint64) string { return strconv.FormatUint(id, 10) }, now)
	if row := page.GetPlayer(); row.GetSteamId() != a || len(row.GetMembers()) != 2 || row.GetName() != strconv.FormatUint(a, 10) {
		t.Fatalf("team row = %v, want a leading a and b", row)
	}
}
