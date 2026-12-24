package boards

import (
	"cmp"
	"crypto/sha256"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	scorespb "github.com/paralin/modlock/src/wasm/scores"
	"github.com/pkg/errors"
)

const (
	// EarnedGrace is how long before its report a score may have been
	// earned, so a late report cannot land in a window that already closed.
	EarnedGrace = time.Hour
	// pageRows bounds the rows one read returns.
	pageRows = 50
	// pageDefault is the rows a read without a limit returns.
	pageDefault = 10
)

// Local ranks one session's scores in memory, by the rules a published
// board ranks them by, for a host with no backend: a sandbox or a game on
// the author's computer. Its standings last as long as the Local.
//
// It ranks scores from every server tier, where a published board holds
// back scores from a server below its declared tier; it keeps every other
// rule. It is safe for concurrent use.
type Local struct {
	// mtx guards the fields below.
	mtx sync.Mutex
	// receipts holds each submission's digest by board and receipt key, so
	// a resent submission changes nothing.
	receipts map[string][sha256.Size]byte
	// standings holds each entrant's standing in each ranking.
	standings map[ranking]map[uint64]*standing
	// teams names the members of each team entrant.
	teams map[uint64][]uint64
}

// NewLocal returns an empty Local.
func NewLocal() *Local {
	return &Local{
		receipts:  map[string][sha256.Size]byte{},
		standings: map[ranking]map[uint64]*standing{},
		teams:     map[uint64][]uint64{},
	}
}

// Record ranks the entries of sub at now. It refuses the whole submission
// or none of it; a resent submission changes nothing, and a different one
// with the same key is refused. It returns why the board holds back any
// entry of an accepted submission, a value outside its lowest and highest,
// or "" when every entry ranks.
func (l *Local) Record(sub Submission, now time.Time) (string, error) {
	// Check the submission before it claims its receipt.
	board := sub.Board
	if err := sub.check(); err != nil {
		return "", err
	}
	recorded := now.UnixMilli()
	earned := min(cmp.Or(sub.Earned, recorded), recorded)
	if earned < recorded-EarnedGrace.Milliseconds() {
		return "", errors.Errorf("a score earned more than %s before its report does not rank", EarnedGrace)
	}

	// Claim the receipt; a replay returns before anything moves.
	l.mtx.Lock()
	defer l.mtx.Unlock()
	receipt := board.GetName() + "/" + sub.Key
	digest := sub.digest(board.GetVersion())
	if kept, ok := l.receipts[receipt]; ok {
		if kept != digest {
			return "", errors.New("a different score submission already uses this key")
		}
		return "", nil
	}
	l.receipts[receipt] = digest

	// Fold each entry into its standing in every window the board keeps. A
	// value outside the board's range is held: it ranks nowhere.
	partition := partitionKey(board, sub.Partition)
	var held []string
	for _, entry := range sub.Entries {
		// Hold a value the board does not rank.
		if reason := heldValue(board, entry.Value); reason != "" {
			held = append(held, reason)
			continue
		}

		// Rank a team as one entrant, remembering its members.
		entrant := entry.SteamID
		if len(entry.Members) != 0 {
			entrant = TeamEntrant(entry.Members)
			l.teams[entrant] = slices.Sorted(slices.Values(entry.Members))
		}

		// Keep the score in each window's ranking.
		for _, window := range Windows(board) {
			at := ranking{board: board.GetName(), partition: partition, window: windowKey(window, earned)}
			rows := l.standings[at]
			if rows == nil {
				rows = map[uint64]*standing{}
				l.standings[at] = rows
			}
			rows[entrant] = keep(board, rows[entrant], entry, earned)
		}
	}
	return strings.Join(held, "; "), nil
}

// Page reads the page of board that query selects at now, with viewer's own
// standing when viewer, a player or TeamEntrant, holds one. names gives each
// player's name. An omitted window reads all time, and an omitted partition
// value reads the partition's first declared value. A window or partition
// the board does not keep reads empty.
func (l *Local) Page(board *scorespb.Board, query *scorespb.BoardQuery, viewer uint64, names func(uint64) string, now time.Time) *scorespb.BoardPage {
	// Resolve the window the query selects.
	page := &scorespb.BoardPage{}
	window := cmp.Or(query.GetWindow(), scorespb.Window_WINDOW_ALL_TIME)
	if !slices.Contains(Windows(board), window) {
		return page
	}

	// Fill each partition the query omits with its first declared value.
	partition := map[string]string{}
	maps.Copy(partition, query.GetPartition())
	for _, declared := range board.GetPartitions() {
		if partition[declared.GetName()] == "" && len(declared.GetValues()) != 0 {
			partition[declared.GetName()] = declared.GetValues()[0]
		}
	}
	if Partitioned(board, partition) != nil {
		return page
	}
	at := ranking{board: board.GetName(), partition: partitionKey(board, partition), window: windowKey(window, now.UnixMilli())}

	// Rank the entrants.
	l.mtx.Lock()
	defer l.mtx.Unlock()
	rows := l.standings[at]
	ranked := slices.SortedFunc(maps.Keys(rows), func(a, b uint64) int {
		x, y := rows[a], rows[b]
		return cmp.Or(cmp.Compare(x.ordered, y.ordered), cmp.Compare(x.tiebreak, y.tiebreak),
			cmp.Compare(x.earned, y.earned), cmp.Compare(a, b))
	})

	// Cut the page and find the viewer.
	limit := int(cmp.Or(min(query.GetLimit(), pageRows), pageDefault))
	start := min(int(query.GetOffset()), len(ranked))
	for i, entrant := range ranked[start:min(start+limit, len(ranked))] {
		page.Rows = append(page.Rows, l.row(entrant, rows[entrant], start+i+1, names))
	}
	if i := slices.Index(ranked, viewer); viewer != 0 && i >= 0 {
		page.Player = l.row(viewer, rows[viewer], i+1, names)
	}
	return page
}

// row writes entrant's standing at rank, naming a team by its members and
// leading with the first.
func (l *Local) row(entrant uint64, kept *standing, rank int, names func(uint64) string) *scorespb.Standing {
	// Fill the row, then name a team's members.
	row := &scorespb.Standing{
		Rank: uint32(rank), SteamId: entrant, Name: names(entrant),
		Value: kept.value, Tiebreak: kept.tiebreak, Count: kept.count,
	}
	for _, member := range l.teams[entrant] {
		row.Members = append(row.Members, &scorespb.Member{SteamId: member, Name: names(member)})
	}
	if len(row.Members) != 0 {
		row.SteamId, row.Name = row.Members[0].GetSteamId(), row.Members[0].GetName()
	}
	return row
}

// heldValue says why board holds value back, outside its lowest or highest,
// or is "" when value ranks.
func heldValue(board *scorespb.Board, value int64) string {
	text := strconv.FormatInt(value, 10)
	switch {
	case board.Lowest != nil && value < board.GetLowest():
		return text + " is below the board's lowest, " + strconv.FormatInt(board.GetLowest(), 10)
	case board.Highest != nil && value > board.GetHighest():
		return text + " is above the board's highest, " + strconv.FormatInt(board.GetHighest(), 10)
	}
	return ""
}

// partitionKey names one value of each of board's partitions, in their
// declared order, as name=value pairs joined by slashes.
func partitionKey(board *scorespb.Board, values map[string]string) string {
	parts := make([]string, len(board.GetPartitions()))
	for i, partition := range board.GetPartitions() {
		parts[i] = partition.GetName() + "=" + values[partition.GetName()]
	}
	return strings.Join(parts, "/")
}

// windowKey names the window that holds a score earned at unixMillis: all
// time, its UTC day, or its week from Monday 00:00 UTC, named by the day it
// starts.
func windowKey(window scorespb.Window, unixMillis int64) string {
	day := time.UnixMilli(unixMillis).UTC().Truncate(24 * time.Hour)
	switch window {
	case scorespb.Window_WINDOW_DAY:
		return "day:" + day.Format(time.DateOnly)
	case scorespb.Window_WINDOW_WEEK:
		monday := day.AddDate(0, 0, -((int(day.Weekday()) + 6) % 7))
		return "week:" + monday.Format(time.DateOnly)
	}
	return "all"
}
