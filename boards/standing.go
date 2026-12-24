package boards

import scorespb "github.com/paralin/modlock/src/wasm/scores"

// ranking names one ranked list: a board's partition in one window.
type ranking struct {
	// board is the board's name.
	board string
	// partition is the partition's key, as partitionKey writes it.
	partition string
	// window is the window's key, as windowKey writes it.
	window string
}

// standing is what one entrant keeps in one ranking.
type standing struct {
	// value is the kept value.
	value int64
	// ordered ranks the value, lowest first: the value, negated on a
	// descending board.
	ordered int64
	// tiebreak orders equal values, lowest first.
	tiebreak int64
	// earned is when the kept score was earned, in Unix milliseconds.
	earned int64
	// count is how many scores the entrant reported here.
	count uint32
}

// keep folds entry, earned at earned, into kept by board's keep rule; kept
// is nil for the entrant's first score here.
func keep(board *scorespb.Board, kept *standing, entry Entry, earned int64) *standing {
	// A first score is kept as it is; a count starts at one.
	sign := int64(1)
	if board.GetOrder() == scorespb.Board_ORDER_DESCENDING {
		sign = -1
	}
	next := standing{value: entry.Value, tiebreak: entry.Tiebreak, earned: earned}
	if board.GetKeep() == scorespb.Board_KEEP_COUNT {
		next.value = 1
	}
	next.ordered, next.count = sign*next.value, 1
	if kept == nil {
		return &next
	}

	// Each rule keeps a value and what ranks it; a sum saturates.
	switch board.GetKeep() {
	case scorespb.Board_KEEP_SUM, scorespb.Board_KEEP_COUNT:
		next.value = clamp(kept.value + next.value)
		next.ordered = sign * next.value
		next.tiebreak = kept.tiebreak
		next.earned = max(kept.earned, earned)
	case scorespb.Board_KEEP_LATEST:
		if earned < kept.earned {
			next = *kept
		}
	default:
		if next.ordered > kept.ordered || (next.ordered == kept.ordered && next.tiebreak >= kept.tiebreak) {
			next = *kept
		}
	}
	next.count = kept.count + 1
	return &next
}

// clamp saturates a sum at MaxScoreValue either side of zero.
func clamp(value int64) int64 {
	return max(-MaxScoreValue, min(MaxScoreValue, value))
}
