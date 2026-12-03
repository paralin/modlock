package boards

import (
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"maps"
	"slices"
	"strconv"

	scorespb "github.com/paralin/modlock/src/wasm/scores"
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
