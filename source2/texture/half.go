package texture

import (
	"math"
	"math/bits"
)

// bc6hTop is the largest half float a block can hold, just under infinity.
const bc6hTop = 0x7bff

// halfFloat returns the value of a half float that is not negative.
func halfFloat(h uint16) float32 {
	exponent, fraction := uint32(h>>10&31), uint32(h&0x3ff)
	switch {
	case exponent == 31:
		return float32(math.Inf(1))
	case exponent > 0:
		return math.Float32frombits((exponent+112)<<23 | fraction<<13)
	case fraction == 0:
		return 0
	}
	shift := uint32(bits.LeadingZeros32(fraction)) - 21
	return math.Float32frombits((113-shift)<<23 | (fraction<<shift&0x3ff)<<13)
}

// toHalf returns the nearest half float a BC6H block can hold. What is not a
// number, or below zero, is black.
func toHalf(v float32) uint16 {
	switch {
	case !(v > 0):
		return 0
	case v >= 65504:
		return bc6hTop
	case v < 1.0/(1<<14):
		return uint16(v*(1<<24) + 0.5)
	}
	word := math.Float32bits(v) + 1<<12
	return min(uint16(word>>13-112<<10), bc6hTop)
}
