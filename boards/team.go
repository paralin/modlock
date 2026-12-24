package boards

import (
	"crypto/sha256"
	"encoding/binary"
	"slices"

	scorespb "github.com/paralin/modlock/src/wasm/scores"
	"github.com/pkg/errors"
)

// teamBase is the lowest team entrant. Team entrants lie in [2^55, 2^56).
// Every individual's SteamID64 has universe 1 in its top byte, at 2^56 and
// above, so a team entrant never names a player.
const teamBase = uint64(1) << 55

// TeamEntrant is the entrant members rank under on a board that ranks
// teams: a hash of their sorted SteamID64s in the team range, so the same
// players in any order are one team.
func TeamEntrant(members []uint64) uint64 {
	// Hash the sorted members into the team range.
	var data []byte
	for _, member := range slices.Sorted(slices.Values(members)) {
		data = binary.BigEndian.AppendUint64(data, member)
	}
	digest := sha256.Sum256(data)
	return teamBase | binary.BigEndian.Uint64(digest[:8])&(teamBase-1)
}

// Teamed checks that a score or read on board names its teammates as the
// board's team takes them: the team size less one on a team board, each a
// different player and none the scoring player, and none on a board of
// single players. player is the scoring or reading player's slot, and
// teammates are the slots of the players the call names.
func Teamed(board *scorespb.Board, player int32, teammates []int32) error {
	// A board of single players names no teammates.
	size := int(board.GetTeamSize())
	if size <= 1 {
		if len(teammates) != 0 {
			return errors.Errorf("board %q ranks single players and takes no teammates", board.GetName())
		}
		return nil
	}

	// A team board names each of the other players once.
	if len(teammates) != size-1 {
		return errors.Errorf("board %q ranks teams of %d and takes %d teammates, not %d", board.GetName(), size, size-1, len(teammates))
	}
	seen := map[int32]struct{}{player: {}}
	for _, teammate := range teammates {
		if _, dup := seen[teammate]; dup {
			return errors.Errorf("board %q names player %d twice in one team", board.GetName(), teammate)
		}
		seen[teammate] = struct{}{}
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
