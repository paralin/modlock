package boards

import (
	"cmp"
	"crypto/sha256"
	"encoding/binary"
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
	// MaxScoreValue bounds a score's magnitude, and a KEEP_SUM standing
	// saturates at it, so a value read as a JSON number stays exact.
	MaxScoreValue = 1<<53 - 1
	// MaxReportScores bounds the scores one submission ranks: the players of
	// the largest match a server reports.
	MaxReportScores = 64
	// MaxKeyBytes bounds the key a mod names for a round or run.
	MaxKeyBytes = 128
	// MaxEvidenceBytes bounds what a submission names as its evidence.
	MaxEvidenceBytes = 256
	// EarnedGrace is how long before its report a score may have been
	// earned, so a late report cannot land in a window that already closed.
	EarnedGrace = time.Hour
	// pageRows bounds the rows one read returns.
	pageRows = 50
	// pageDefault is the rows a read without a limit returns.
	pageDefault = 10
	// unplaced is the tiebreak of a match participant with no place, after
	// every finishing place.
	unplaced = 1 << 32
)

// Local ranks one session's scores in memory, by the rules a published
// board ranks them by, for a host with no backend: a sandbox or a game on
// the author's computer. Its standings last as long as the Local.
//
// It ranks scores from every server tier, where a published board holds
// back scores from a server below its declared tier; it keeps every other
// rule. It is safe for concurrent use.
type Local struct {
	// mu guards the fields below.
	mu sync.Mutex
	// receipts holds each submission's digest by board and receipt key, so
	// a resent submission changes nothing.
	receipts map[string][sha256.Size]byte
	// standings holds each entrant's standing in each ranking.
	standings map[ranking]map[uint64]*standing
	// teams names the members of each team entrant.
	teams map[uint64][]uint64
}

// ranking names one ranked list: a board's partition in one window.
type ranking struct {
	board, partition, window string
}

// standing is what one entrant keeps in one ranking.
type standing struct {
	// value is the kept value, ordered the value that ranks it: the value,
	// negated on a descending board.
	value, ordered int64
	// tiebreak orders equal values, lowest first.
	tiebreak int64
	// earned is when the kept score was earned, in Unix milliseconds.
	earned int64
	// count is how many scores the entrant reported here.
	count uint32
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
	if err := checkSubmission(sub); err != nil {
		return "", err
	}
	earned := sub.Earned
	switch {
	case earned == 0:
		earned = now.UnixMilli()
	case earned < now.UnixMilli()-EarnedGrace.Milliseconds():
		return "", errors.Errorf("a score earned more than %s before its report does not rank", EarnedGrace)
	}
	earned = min(earned, now.UnixMilli())

	// Claim the receipt; a replay returns before anything moves.
	l.mu.Lock()
	defer l.mu.Unlock()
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
		if reason := heldValue(board, entry.Value); reason != "" {
			held = append(held, reason)
			continue
		}
		entrant := entry.SteamID
		if len(entry.Members) != 0 {
			entrant = TeamEntrant(entry.Members)
			l.teams[entrant] = slices.Sorted(slices.Values(entry.Members))
		}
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

// checkSubmission reports why sub cannot rank at all: a rating board, a
// partition the board does not take, an oversized key or evidence, a bad
// team, or no entries, too many or one player twice.
func checkSubmission(sub Submission) error {
	// Check the board, the partition and the receipt's text.
	board := sub.Board
	if board.GetKeep() == scorespb.Board_KEEP_RATING {
		return errors.Errorf("board %q ranks match ratings, not scores", board.GetName())
	}
	if err := Partitioned(board, sub.Partition); err != nil {
		return err
	}
	if sub.Key == "" {
		return errors.New("a score submission needs a receipt key")
	}
	if len(sub.Evidence) > MaxEvidenceBytes {
		return errors.Errorf("a score's evidence is at most %d bytes", MaxEvidenceBytes)
	}

	// Check each entry and its team.
	if len(sub.Entries) == 0 || len(sub.Entries) > MaxReportScores {
		return errors.Errorf("a score submission ranks one to %d players", MaxReportScores)
	}
	seen := map[uint64]bool{}
	for _, entry := range sub.Entries {
		if entry.SteamID == 0 {
			return errors.New("a score needs a player")
		}
		if seen[entry.SteamID] {
			return errors.New("the submission names a player twice")
		}
		seen[entry.SteamID] = true
		if entry.Value < -MaxScoreValue || entry.Value > MaxScoreValue {
			return errors.Errorf("a score is at most %d either side of zero", int64(MaxScoreValue))
		}
		if err := teamed(board, entry); err != nil {
			return err
		}
	}
	return nil
}

// teamed checks that entry names its team as board takes it: no members on
// a board of single players, and the team size of different players, the
// scoring one among them, on a team board.
func teamed(board *scorespb.Board, entry Entry) error {
	// A board of single players takes no teammates.
	size := int(board.GetTeamSize())
	if size <= 1 {
		if len(entry.Members) != 0 {
			return errors.Errorf("board %q ranks single players and takes no teammates", board.GetName())
		}
		return nil
	}

	// A team board takes the team size of different players, the scorer
	// among them.
	members := slices.Sorted(slices.Values(entry.Members))
	if len(slices.Compact(members)) != size || !slices.Contains(members, entry.SteamID) || slices.Contains(members, 0) {
		return errors.Errorf("board %q ranks teams of %d different players", board.GetName(), size)
	}
	return nil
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

// keep folds entry, earned at earned, into kept by board's keep rule; kept
// is nil for the entrant's first score here.
func keep(board *scorespb.Board, kept *standing, entry Entry, earned int64) *standing {
	// A first score is kept as it is; a count starts at one.
	sign := int64(1)
	if board.GetOrder() == scorespb.Board_ORDER_DESCENDING {
		sign = -1
	}
	next := &standing{value: entry.Value, ordered: sign * entry.Value, tiebreak: entry.Tiebreak, earned: earned, count: 1}
	if board.GetKeep() == scorespb.Board_KEEP_COUNT {
		next.value, next.ordered = 1, sign
	}
	if kept == nil {
		return next
	}

	// Each rule keeps a value and what ranks it; a sum saturates.
	count := kept.count + 1
	switch board.GetKeep() {
	case scorespb.Board_KEEP_SUM:
		next = &standing{
			value:    clamp(kept.value + entry.Value),
			ordered:  clamp(kept.ordered + next.ordered),
			tiebreak: kept.tiebreak,
			earned:   max(kept.earned, earned),
		}
	case scorespb.Board_KEEP_COUNT:
		next = &standing{value: int64(count), ordered: sign * int64(count), tiebreak: kept.tiebreak, earned: max(kept.earned, earned)}
	case scorespb.Board_KEEP_LATEST:
		if earned < kept.earned {
			next = kept
		}
	default:
		if next.ordered > kept.ordered || (next.ordered == kept.ordered && next.tiebreak >= kept.tiebreak) {
			next = kept
		}
	}
	folded := *next
	folded.count = count
	return &folded
}

// clamp saturates a sum at MaxScoreValue either side of zero.
func clamp(value int64) int64 {
	return max(-MaxScoreValue, min(MaxScoreValue, value))
}

// Page reads the page of board that query selects at now, with viewer's own
// standing when viewer, a player or TeamEntrant, holds one. names gives each
// player's name. An omitted window reads all time, and an omitted partition
// value reads the partition's first declared value. A window or partition
// the board does not keep reads empty.
func (l *Local) Page(board *scorespb.Board, query *scorespb.BoardQuery, viewer uint64, names func(uint64) string, now time.Time) *scorespb.BoardPage {
	// Resolve the window the query selects.
	page := &scorespb.BoardPage{}
	window := query.GetWindow()
	if window == scorespb.Window_WINDOW_UNKNOWN {
		window = scorespb.Window_WINDOW_ALL_TIME
	}
	if !slices.Contains(Windows(board), window) {
		return page
	}

	// Fill each partition the query omits with its first declared value.
	partition := maps.Clone(query.GetPartition())
	for _, declared := range board.GetPartitions() {
		if partition[declared.GetName()] == "" && len(declared.GetValues()) != 0 {
			if partition == nil {
				partition = map[string]string{}
			}
			partition[declared.GetName()] = declared.GetValues()[0]
		}
	}
	if Partitioned(board, partition) != nil {
		return page
	}
	at := ranking{board: board.GetName(), partition: partitionKey(board, partition), window: windowKey(window, now.UnixMilli())}

	// Rank the entrants.
	l.mu.Lock()
	defer l.mu.Unlock()
	rows := l.standings[at]
	ranked := slices.SortedFunc(maps.Keys(rows), func(a, b uint64) int {
		x, y := rows[a], rows[b]
		return cmp.Or(cmp.Compare(x.ordered, y.ordered), cmp.Compare(x.tiebreak, y.tiebreak),
			cmp.Compare(x.earned, y.earned), cmp.Compare(a, b))
	})

	// Cut the page and find the viewer.
	limit := int(min(query.GetLimit(), pageRows))
	if limit == 0 {
		limit = pageDefault
	}
	start := min(int(query.GetOffset()), len(ranked))
	end := min(start+limit, len(ranked))
	for i := start; i < end; i++ {
		page.Rows = append(page.Rows, l.row(ranked[i], rows[ranked[i]], i+1, names))
	}
	if i := slices.Index(ranked, viewer); viewer != 0 && i >= 0 {
		page.Player = l.row(viewer, rows[viewer], i+1, names)
	}
	return page
}

// row writes entrant's standing at rank, naming a team by its members and
// leading with the first.
func (l *Local) row(entrant uint64, kept *standing, rank int, names func(uint64) string) *scorespb.Standing {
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

// teamBase and teamMask place team entrants in [2^55, 2^56). Every
// individual's SteamID64 has universe 1 in its top byte, at 2^56 and above,
// so a team entrant never names a player.
const (
	teamBase = uint64(1) << 55
	teamMask = teamBase - 1
)

// TeamEntrant is the entrant members rank under on a board that ranks
// teams: a hash of their sorted SteamID64s in the team range, so the same
// players in any order are one team.
func TeamEntrant(members []uint64) uint64 {
	// Hash the sorted members into the team range.
	sorted := slices.Sorted(slices.Values(members))
	data := make([]byte, 0, 8*len(sorted))
	for _, member := range sorted {
		data = binary.BigEndian.AppendUint64(data, member)
	}
	digest := sha256.Sum256(data)
	return teamBase | binary.BigEndian.Uint64(digest[:8])&teamMask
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
