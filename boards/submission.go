package boards

import (
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"maps"
	"slices"
	"strconv"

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
)

// Submission is one report or match: the entries it ranks together, all or
// none.
type Submission struct {
	// Board is the declared board the entries rank on.
	Board *scorespb.Board
	// Key names the submission's receipt; the same key with the same
	// contents is the same submission. The host frames it, so a mod's own
	// key cannot name another player's implicit one.
	Key string
	// Partition names one value of each of the board's partitions.
	Partition map[string]string
	// Earned is when the scores were earned, in Unix milliseconds; zero
	// means when they are recorded.
	Earned int64
	// Evidence is what the mod names as the scores' evidence.
	Evidence string
	// Entries are the scores, one per player.
	Entries []Entry
}

// digest hashes what the submission ranks, independent of entry order, so a
// resent submission matches its receipt and a different one does not.
func (s Submission) digest(version uint32) [sha256.Size]byte {
	// Encode the entries in Steam ID order, each with its sorted team.
	entries := slices.SortedFunc(slices.Values(s.Entries), func(a, b Entry) int { return cmp.Compare(a.SteamID, b.SteamID) })
	data := binary.BigEndian.AppendUint32(nil, version)
	for _, entry := range entries {
		data = binary.BigEndian.AppendUint64(data, entry.SteamID)
		data = binary.BigEndian.AppendUint64(data, uint64(entry.Value))
		data = binary.BigEndian.AppendUint64(data, uint64(entry.Tiebreak))
		data = binary.BigEndian.AppendUint32(data, uint32(len(entry.Members)))
		for _, member := range slices.Sorted(slices.Values(entry.Members)) {
			data = binary.BigEndian.AppendUint64(data, member)
		}
	}

	// Add what places the scores: when, the evidence and the partition.
	data = binary.BigEndian.AppendUint64(data, uint64(s.Earned))
	data = strconv.AppendQuote(data, s.Evidence)
	for _, name := range slices.Sorted(maps.Keys(s.Partition)) {
		data = strconv.AppendQuote(data, name)
		data = strconv.AppendQuote(data, s.Partition[name])
	}
	return sha256.Sum256(data)
}

// check reports why the submission cannot rank at all: a rating board, a
// partition the board does not take, an oversized key or evidence, a bad
// team, or no entries, too many or one player twice.
func (s Submission) check() error {
	// Check the board, the partition and the receipt's text.
	board := s.Board
	if board.GetKeep() == scorespb.Board_KEEP_RATING {
		return errors.Errorf("board %q ranks match ratings, not scores", board.GetName())
	}
	if err := Partitioned(board, s.Partition); err != nil {
		return err
	}
	if s.Key == "" {
		return errors.New("a score submission needs a receipt key")
	}
	if len(s.Evidence) > MaxEvidenceBytes {
		return errors.Errorf("a score's evidence is at most %d bytes", MaxEvidenceBytes)
	}

	// Check each entry and its team.
	if len(s.Entries) == 0 || len(s.Entries) > MaxReportScores {
		return errors.Errorf("a score submission ranks one to %d players", MaxReportScores)
	}
	seen := map[uint64]bool{}
	for _, entry := range s.Entries {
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
