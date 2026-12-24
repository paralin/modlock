// Package boards holds the rules for the boards a mod declares in its
// manifest: which declarations a build may carry, and which partition values a
// score may name. A host that serves the scores service checks reports with
// the same rules.
package boards

import (
	"regexp"
	"slices"

	"github.com/paralin/modlock/src/wasm"
	scorespb "github.com/paralin/modlock/src/wasm/scores"
	"github.com/pkg/errors"
)

const (
	// limit bounds how many boards a mod declares.
	limit = 32
	// MaxTeamSize is the most players a team board's team holds.
	MaxTeamSize = 4
	// partitionLimit bounds the partitions of one board, so a score updates
	// a bounded number of rankings.
	partitionLimit = 4
	// valueLimit bounds the declared values of one partition.
	valueLimit = 256
)

var (
	// namePattern matches a board name.
	namePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.]{0,63}$`)
	// partitionPattern matches a partition name.
	partitionPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.]{0,31}$`)
	// valuePattern matches a partition value.
	valuePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
)

// Find returns the board named name that manifest declares, or nil.
func Find(manifest *wasm.Manifest, name string) *scorespb.Board {
	for _, board := range manifest.GetBoards() {
		if board.GetName() == name {
			return board
		}
	}
	return nil
}

// Windows returns the windows board keeps standings for: its declared
// windows, or all time alone when it declares none.
func Windows(board *scorespb.Board) []scorespb.Window {
	if len(board.GetWindows()) == 0 {
		return []scorespb.Window{scorespb.Window_WINDOW_ALL_TIME}
	}
	return board.GetWindows()
}

// Validate checks the boards manifest declares.
func Validate(manifest *wasm.Manifest) error {
	// Check each board, and that no name is declared twice.
	boards := manifest.GetBoards()
	if len(boards) > limit {
		return errors.Errorf("mod.json declares more than %d boards", limit)
	}
	seen := make(map[string]struct{}, len(boards))
	for _, board := range boards {
		if err := validate(board); err != nil {
			return err
		}
		if _, dup := seen[board.GetName()]; dup {
			return errors.Errorf("mod.json declares board %q twice", board.GetName())
		}
		seen[board.GetName()] = struct{}{}
	}
	return nil
}

// validate checks one declared board.
func validate(board *scorespb.Board) error {
	// Check the name the code reports to.
	name := board.GetName()
	if !namePattern.MatchString(name) {
		return errors.Errorf("board %q name must be up to 64 letters, digits, underscores and dots, starting with a letter or underscore", name)
	}

	// Check how the board ranks and keeps values.
	switch board.GetUnit() {
	case scorespb.Board_UNIT_NUMBER, scorespb.Board_UNIT_MILLISECONDS:
	default:
		return errors.Errorf("board %q unit must be UNIT_NUMBER or UNIT_MILLISECONDS", name)
	}
	switch board.GetOrder() {
	case scorespb.Board_ORDER_DESCENDING, scorespb.Board_ORDER_ASCENDING:
	default:
		return errors.Errorf("board %q order must be ORDER_DESCENDING or ORDER_ASCENDING", name)
	}
	switch board.GetKeep() {
	case scorespb.Board_KEEP_BEST, scorespb.Board_KEEP_SUM, scorespb.Board_KEEP_COUNT, scorespb.Board_KEEP_LATEST:
		if board.GetRating() != scorespb.Board_RATING_UNKNOWN {
			return errors.Errorf("board %q names a rating, which only KEEP_RATING takes", name)
		}
	case scorespb.Board_KEEP_RATING:
		switch board.GetRating() {
		case scorespb.Board_RATING_ELO, scorespb.Board_RATING_GLICKO2:
		default:
			return errors.Errorf("board %q rating must be RATING_ELO or RATING_GLICKO2", name)
		}
		if board.GetOrder() != scorespb.Board_ORDER_DESCENDING {
			return errors.Errorf("board %q ranks a rating, which must be ORDER_DESCENDING", name)
		}
	default:
		return errors.Errorf("board %q keep must be KEEP_BEST, KEEP_SUM, KEEP_COUNT, KEEP_LATEST or KEEP_RATING", name)
	}
	if board.Lowest != nil && board.Highest != nil && board.GetLowest() > board.GetHighest() {
		return errors.Errorf("board %q lowest is above its highest", name)
	}

	// Check the team size: single players, or teams of two to four that
	// keep no rating.
	switch size := board.GetTeamSize(); {
	case size > MaxTeamSize:
		return errors.Errorf("board %q teamSize must be %d or less", name, MaxTeamSize)
	case size > 1 && board.GetKeep() == scorespb.Board_KEEP_RATING:
		return errors.Errorf("board %q ranks teams, which keep no rating", name)
	}

	// Check the windows, tier and HUD.
	windows := make(map[scorespb.Window]struct{}, len(board.GetWindows()))
	for _, window := range board.GetWindows() {
		switch window {
		case scorespb.Window_WINDOW_ALL_TIME, scorespb.Window_WINDOW_DAY, scorespb.Window_WINDOW_WEEK:
		default:
			return errors.Errorf("board %q window must be WINDOW_ALL_TIME, WINDOW_DAY or WINDOW_WEEK", name)
		}
		if _, dup := windows[window]; dup {
			return errors.Errorf("board %q lists window %s twice", name, window)
		}
		windows[window] = struct{}{}
	}
	switch board.GetTier() {
	case scorespb.Tier_TIER_UNKNOWN, scorespb.Tier_TIER_HOSTED, scorespb.Tier_TIER_ADMITTED, scorespb.Tier_TIER_DEDICATED:
	default:
		return errors.Errorf("board %q tier must be TIER_HOSTED, TIER_ADMITTED or TIER_DEDICATED", name)
	}
	switch board.GetHud() {
	case scorespb.Hud_HUD_UNKNOWN, scorespb.Hud_HUD_END_CARD:
	default:
		return errors.Errorf("board %q hud must be HUD_END_CARD or unset", name)
	}

	// Check the partitions.
	if len(board.GetPartitions()) > partitionLimit {
		return errors.Errorf("board %q declares more than %d partitions", name, partitionLimit)
	}
	partitions := make(map[string]struct{}, len(board.GetPartitions()))
	for _, partition := range board.GetPartitions() {
		if !partitionPattern.MatchString(partition.GetName()) {
			return errors.Errorf("board %q partition %q name must be up to 32 letters, digits, underscores and dots, starting with a letter or underscore",
				name, partition.GetName())
		}
		if _, dup := partitions[partition.GetName()]; dup {
			return errors.Errorf("board %q declares partition %q twice", name, partition.GetName())
		}
		partitions[partition.GetName()] = struct{}{}
		if err := validateValues(name, partition); err != nil {
			return err
		}
	}
	return nil
}

// validateValues checks the values partition of the board named board accepts.
func validateValues(board string, partition *scorespb.Partition) error {
	// Bound the values, then check that each is a word listed once.
	values := partition.GetValues()
	if len(values) > valueLimit {
		return errors.Errorf("board %q partition %q lists more than %d values", board, partition.GetName(), valueLimit)
	}
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		if !valuePattern.MatchString(value) {
			return errors.Errorf("board %q partition %q value %q must be a short word", board, partition.GetName(), value)
		}
		if _, dup := seen[value]; dup {
			return errors.Errorf("board %q partition %q lists value %q twice", board, partition.GetName(), value)
		}
		seen[value] = struct{}{}
	}
	return nil
}

// Partitioned checks that values names one accepted value for each of
// board's partitions and nothing else.
func Partitioned(board *scorespb.Board, values map[string]string) error {
	// With as many values as partitions, one value for each leaves no other.
	partitions := board.GetPartitions()
	if len(values) != len(partitions) {
		return errors.Errorf("board %q takes %d partition values, not %d", board.GetName(), len(partitions), len(values))
	}
	for _, partition := range partitions {
		value, ok := values[partition.GetName()]
		if !ok {
			return errors.Errorf("board %q needs a %s", board.GetName(), partition.GetName())
		}
		if !valuePattern.MatchString(value) {
			return errors.Errorf("board %q %s %q must be a short word", board.GetName(), partition.GetName(), value)
		}
		if declared := partition.GetValues(); len(declared) != 0 && !slices.Contains(declared, value) {
			return errors.Errorf("board %q has no %s %q", board.GetName(), partition.GetName(), value)
		}
	}
	return nil
}
