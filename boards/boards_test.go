package boards

import (
	"fmt"
	"strings"
	"testing"

	"github.com/paralin/modlock/src/wasm"
	scorespb "github.com/paralin/modlock/src/wasm/scores"
)

// trial returns a valid board: a best time per course, kept all time and each
// week.
func trial() *scorespb.Board {
	return &scorespb.Board{
		Name: "trial.time", Unit: scorespb.Board_UNIT_MILLISECONDS, Order: scorespb.Board_ORDER_ASCENDING,
		Keep: scorespb.Board_KEEP_BEST, Windows: []scorespb.Window{scorespb.Window_WINDOW_ALL_TIME, scorespb.Window_WINDOW_WEEK},
		Partitions: []*scorespb.Partition{{Name: "course", Values: []string{"canyon", "mesa"}}},
	}
}

// duel returns a valid board that ranks a rating.
func duel() *scorespb.Board {
	return &scorespb.Board{Name: "duel", Unit: scorespb.Board_UNIT_NUMBER, Order: scorespb.Board_ORDER_DESCENDING,
		Keep: scorespb.Board_KEEP_RATING, Rating: scorespb.Board_RATING_ELO}
}

// TestValidate accepts well formed boards and refuses each malformed
// declaration a mod author could write.
func TestValidate(t *testing.T) {
	// Boards that keep values and ratings are both valid.
	if err := Validate(&wasm.Manifest{Boards: []*scorespb.Board{trial(), duel()}}); err != nil {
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
		"tier must be":               func(b *scorespb.Board) { b.Tier = 99 },
		"hud must be":                func(b *scorespb.Board) { b.Hud = 99 },
		"keep must be":               func(b *scorespb.Board) { b.Keep = scorespb.Board_KEEP_UNKNOWN },
		"must be ORDER_DESCENDING": func(b *scorespb.Board) {
			b.Keep, b.Rating = scorespb.Board_KEEP_RATING, scorespb.Board_RATING_GLICKO2
		},
		"keep no rating": func(b *scorespb.Board) {
			b.Order, b.Keep, b.Rating, b.TeamSize = scorespb.Board_ORDER_DESCENDING, scorespb.Board_KEEP_RATING, scorespb.Board_RATING_ELO, 2
		},
		"value \"mesa\" twice":     func(b *scorespb.Board) { b.Partitions[0].Values = []string{"mesa", "mesa"} },
		"\"2nd lap\" name must be": func(b *scorespb.Board) { b.Partitions[0].Name = "2nd lap" },
		"more than 256 values": func(b *scorespb.Board) {
			b.Partitions[0].Values = nil
			for i := range valueLimit + 1 {
				b.Partitions[0].Values = append(b.Partitions[0].Values, fmt.Sprint("course", i))
			}
		},
		"more than 4 partitions": func(b *scorespb.Board) {
			for i := range partitionLimit {
				b.Partitions = append(b.Partitions, &scorespb.Partition{Name: fmt.Sprint("extra", i)})
			}
		},
	} {
		board := trial()
		change(board)
		err := Validate(&wasm.Manifest{Boards: []*scorespb.Board{board}})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v", want, err)
		}
	}

	// A manifest names each board once and bounds how many it declares.
	if err := Validate(&wasm.Manifest{Boards: []*scorespb.Board{trial(), trial()}}); err == nil {
		t.Error("a board declared twice was accepted")
	}
	many := &wasm.Manifest{}
	for i := range limit + 1 {
		board := trial()
		board.Name = fmt.Sprint("trial", i)
		many.Boards = append(many.Boards, board)
	}
	if err := Validate(many); err == nil || !strings.Contains(err.Error(), "more than 32 boards") {
		t.Errorf("%d boards: got %v", limit+1, err)
	}
}

// TestTeamed checks that a team board takes the team's other players, each
// once, and that a board of single players takes none.
func TestTeamed(t *testing.T) {
	// A pair names its other player.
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

	// A single player names nobody.
	if Teamed(trial(), 0, []int32{3}) == nil {
		t.Error("a board of single players took a teammate")
	}
	if err := Teamed(trial(), 0, nil); err != nil {
		t.Errorf("a single player refused: %v", err)
	}
}

// TestPartitioned checks that a score names one accepted value for each
// partition of its board and nothing else.
func TestPartitioned(t *testing.T) {
	// A partition that lists its values takes only those.
	board := trial()
	if err := Partitioned(board, map[string]string{"course": "mesa"}); err != nil {
		t.Errorf("declared course refused: %v", err)
	}
	for _, values := range []map[string]string{nil, {"course": "dune"}, {"course": "mesa", "lap": "1"}, {"lap": "1"}} {
		if Partitioned(board, values) == nil {
			t.Errorf("partition %v accepted", values)
		}
	}

	// A partition that lists none takes any short word.
	board.Partitions[0].Values = nil
	if err := Partitioned(board, map[string]string{"course": "dune"}); err != nil {
		t.Errorf("an open course refused: %v", err)
	}
	if Partitioned(board, map[string]string{"course": "two words"}) == nil {
		t.Error("an open course took a value that is not a word")
	}
}
