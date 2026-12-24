package kv3

import "github.com/pkg/errors"

// DefaultLimit is the memory Decode may take, about twice what the largest
// resource in Deadlock needs, the physics of its main map.
const DefaultLimit Limit = 1 << 30

// ErrLimit reports data that needs more memory than its Limit has left.
var ErrLimit = errors.New("KeyValues3 data needs more memory than its limit allows")

// What a Limit charges for each part of decoded data, in bytes: the most Go
// allocates for it on a 64-bit machine, apart from the rounding of large
// arrays.
const (
	// stringCost is a string's header and the rounding of its text.
	stringCost = 32
	// valueCost is an array's slot for a value and the number in it.
	valueCost = 24
	// headerCost is what a string, blob or array value takes beyond a number.
	headerCost = 24
	// objectCost is an object with room for the eight members the smallest
	// map holds.
	objectCost = 336
	// memberCost is a member's key and value in the emptiest map Go makes for
	// a given length, and the number in it.
	memberCost = 88
)

// Limit is how many bytes of memory decoding may still take. Decoding charges
// it for each buffer, string and value before allocating it, and never pays
// back, so a caller that decodes several pieces of data from one source bounds
// them together by passing them through one Limit.
type Limit int64

// charge takes the cost of count parts from the limit, or returns ErrLimit and
// takes nothing when it has less left.
func (l *Limit) charge(count, cost int) error {
	if count < 0 {
		return errTruncated
	}
	if int64(count) > int64(*l)/int64(cost) {
		return ErrLimit
	}
	*l -= Limit(count) * Limit(cost)
	return nil
}
