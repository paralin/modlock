package sourcemap

import (
	"strings"

	"github.com/pkg/errors"
)

// base64Digits are the digits of a VLQ field, in value order.
const base64Digits = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"

// decodeVLQ decodes a segment's fields. Each base64 digit holds five bits,
// lowest first, and a sixth that continues the value; a value's lowest bit
// is its sign.
func decodeVLQ(field string) ([]int, error) {
	// Build each value from its digits.
	var values []int
	value, shift := 0, 0
	for i := range len(field) {
		// Add the digit's five bits to the value.
		digit := strings.IndexByte(base64Digits, field[i])
		if digit < 0 {
			return nil, errors.Errorf("source map mapping %q has a character outside base64", field)
		}
		value |= (digit & 31) << shift

		// Read on while the digit continues the value.
		if digit&32 != 0 {
			shift += 5
			if shift > 30 {
				return nil, errors.Errorf("source map mapping %q holds a value too large", field)
			}
			continue
		}

		// Apply the sign and start the next value.
		if value&1 != 0 {
			value = -(value >> 1)
		} else {
			value >>= 1
		}
		values = append(values, value)
		value, shift = 0, 0
	}
	if shift != 0 {
		return nil, errors.Errorf("source map mapping %q ends inside a value", field)
	}
	return values, nil
}
