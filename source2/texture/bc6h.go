package texture

import (
	"encoding/binary"
	"math"
	"math/bits"
	"strings"
)

// bc6hMode is one of the ways a BC6H block stores its endpoints. The game's
// textures are all of the unsigned kind.
type bc6hMode struct {
	// base is the bits of the first endpoint, and deltas the bits of the
	// others, by channel.
	base   int
	deltas [3]int
	// regions is how many lines through color space the block has.
	regions int
	// absolute marks a mode whose other endpoints are not differences.
	absolute bool
	// layout names where each bit after the mode goes, in order: an endpoint
	// w, x, y or z of a channel, and the bits, first to last.
	layout string
	// fields is the layout, bit by bit.
	fields []bc6hField
}

// bc6hField is where one stored bit goes.
type bc6hField struct{ channel, end, bit uint8 }

// bc6hModes are the modes by the number that opens a block, from the BPTC
// format specification.
var bc6hModes = map[uint64]*bc6hMode{
	0x00: {base: 10, deltas: [3]int{5, 5, 5}, regions: 2, layout: "gy4 by4 bz4 rw0-9 gw0-9 bw0-9 rx0-4 gz4 gy0-3 gx0-4 bz0 gz0-3 bx0-4 bz1 by0-3 ry0-4 bz2 rz0-4 bz3"},
	0x01: {base: 7, deltas: [3]int{6, 6, 6}, regions: 2, layout: "gy5 gz4 gz5 rw0-6 bz0 bz1 by4 gw0-6 by5 bz2 gy4 bw0-6 bz3 bz5 bz4 rx0-5 gy0-3 gx0-5 gz0-3 bx0-5 by0-3 ry0-5 rz0-5"},
	0x02: {base: 11, deltas: [3]int{5, 4, 4}, regions: 2, layout: "rw0-9 gw0-9 bw0-9 rx0-4 rw10 gy0-3 gx0-3 gw10 bz0 gz0-3 bx0-3 bw10 bz1 by0-3 ry0-4 bz2 rz0-4 bz3"},
	0x06: {base: 11, deltas: [3]int{4, 5, 4}, regions: 2, layout: "rw0-9 gw0-9 bw0-9 rx0-3 rw10 gz4 gy0-3 gx0-4 gw10 gz0-3 bx0-3 bw10 bz1 by0-3 ry0-3 bz0 bz2 rz0-3 gy4 bz3"},
	0x0a: {base: 11, deltas: [3]int{4, 4, 5}, regions: 2, layout: "rw0-9 gw0-9 bw0-9 rx0-3 rw10 by4 gy0-3 gx0-3 gw10 bz0 gz0-3 bx0-4 bw10 by0-3 ry0-3 bz1 bz2 rz0-3 bz4 bz3"},
	0x0e: {base: 9, deltas: [3]int{5, 5, 5}, regions: 2, layout: "rw0-8 by4 gw0-8 gy4 bw0-8 bz4 rx0-4 gz4 gy0-3 gx0-4 bz0 gz0-3 bx0-4 bz1 by0-3 ry0-4 bz2 rz0-4 bz3"},
	0x12: {base: 8, deltas: [3]int{6, 5, 5}, regions: 2, layout: "rw0-7 gz4 by4 gw0-7 bz2 gy4 bw0-7 bz3 bz4 rx0-5 gy0-3 gx0-4 bz0 gz0-3 bx0-4 bz1 by0-3 ry0-5 rz0-5"},
	0x16: {base: 8, deltas: [3]int{5, 6, 5}, regions: 2, layout: "rw0-7 bz0 by4 gw0-7 gy5 gy4 bw0-7 gz5 bz4 rx0-4 gz4 gy0-3 gx0-5 gz0-3 bx0-4 bz1 by0-3 ry0-4 bz2 rz0-4 bz3"},
	0x1a: {base: 8, deltas: [3]int{5, 5, 6}, regions: 2, layout: "rw0-7 bz1 by4 gw0-7 by5 gy4 bw0-7 bz5 bz4 rx0-4 gz4 gy0-3 gx0-4 bz0 gz0-3 bx0-5 by0-3 ry0-4 bz2 rz0-4 bz3"},
	0x1e: {base: 6, deltas: [3]int{6, 6, 6}, regions: 2, absolute: true, layout: "rw0-5 gz4 bz0 bz1 by4 gw0-5 gy5 by5 bz2 gy4 bw0-5 gz5 bz3 bz5 bz4 rx0-5 gy0-3 gx0-5 gz0-3 bx0-5 by0-3 ry0-5 rz0-5"},
	0x03: {base: 10, deltas: [3]int{10, 10, 10}, regions: 1, absolute: true, layout: "rw0-9 gw0-9 bw0-9 rx0-9 gx0-9 bx0-9"},
	0x07: {base: 11, deltas: [3]int{9, 9, 9}, regions: 1, layout: "rw0-9 gw0-9 bw0-9 rx0-8 rw10 gx0-8 gw10 bx0-8 bw10"},
	0x0b: {base: 12, deltas: [3]int{8, 8, 8}, regions: 1, layout: "rw0-9 gw0-9 bw0-9 rx0-7 rw11-10 gx0-7 gw11-10 bx0-7 bw11-10"},
	0x0f: {base: 16, deltas: [3]int{4, 4, 4}, regions: 1, layout: "rw0-9 gw0-9 bw0-9 rx0-3 rw15-10 gx0-3 gw15-10 bx0-3 bw15-10"},
}

func init() {
	number := func(text string) int {
		n := 0
		for _, digit := range text {
			n = n*10 + int(digit-'0')
		}
		return n
	}
	for _, mode := range bc6hModes {
		for _, run := range strings.Fields(mode.layout) {
			first, last, ranged := strings.Cut(run[2:], "-")
			from, to := number(first), number(first)
			if ranged {
				to = number(last)
			}
			step := 1
			if to < from {
				step = -1
			}
			for bit := from; ; bit += step {
				mode.fields = append(mode.fields, bc6hField{
					channel: uint8(strings.IndexByte("rgb", run[0])),
					end:     uint8(strings.IndexByte("wxyz", run[1])),
					bit:     uint8(bit),
				})
				if bit == to {
					break
				}
			}
		}
	}
}

// bc6hTop is the largest half float a block can hold, just under infinity.
const bc6hTop = 0x7bff

// unquantize widens an endpoint of so many bits to the 16 the block blends in.
func unquantize(v, size int) int {
	switch {
	case size >= 15 || v == 0:
		return v
	case v == 1<<size-1:
		return 0xffff
	default:
		return (v<<16 + 0x8000) >> size
	}
}

// DecodeBC6H reads one unsigned BC6H block as 16 linear colors, row by row.
// A block of a reserved mode is black, as a GPU draws it.
func DecodeBC6H(block []byte, texels *[16][3]float32) {
	// Find the mode, which is two bits or five.
	low, high := binary.LittleEndian.Uint64(block), binary.LittleEndian.Uint64(block[8:])
	number, at := low&3, uint(2)
	if number > 1 {
		number, at = low&31, 5
	}
	mode := bc6hModes[number]
	*texels = [16][3]float32{}
	if mode == nil {
		return
	}
	take := func(count uint) int {
		v := low >> at
		if at >= 64 {
			v = high >> (at - 64)
		} else if at > 0 {
			v |= high << (64 - at)
		}
		at += count
		return int(v & (1<<count - 1))
	}

	// Gather the endpoints, and add the differences to the first.
	var ends [3][4]int
	for _, f := range mode.fields {
		ends[f.channel][f.end] |= take(1) << f.bit
	}
	partition := 0
	if mode.regions == 2 {
		partition = take(5)
	}
	for c := range ends {
		first := ends[c][0]
		for e := range ends[c][:mode.regions*2] {
			if e > 0 && !mode.absolute {
				size := mode.deltas[c]
				delta := ends[c][e]
				if delta>>(size-1) != 0 {
					delta -= 1 << size
				}
				ends[c][e] = (first + delta) & (1<<mode.base - 1)
			}
			ends[c][e] = unquantize(ends[c][e], mode.base)
		}
	}

	// Blend each texel between its region's two. A region's anchor stores one
	// bit less.
	size, weights := uint(4), bc7Weights[2]
	if mode.regions == 2 {
		size, weights = 3, bc7Weights[1]
	}
	for i := range texels {
		region, anchor := 0, 0
		if mode.regions == 2 {
			region = int(bc7Partitions2[partition] >> i & 1)
			if region == 1 {
				anchor = int(bc7Anchors2[partition])
			}
		}
		count := size
		if i == anchor {
			count--
		}
		w := weights[take(count)]
		for c := range 3 {
			blend := (ends[c][region*2]*(64-w) + ends[c][region*2+1]*w + 32) >> 6
			texels[i][c] = halfFloat(uint16(blend * 31 >> 6))
		}
	}
}

// bc6hLines are the modes with one line through color space, the most exact
// endpoints first.
var bc6hLines = []uint64{0x0f, 0x0b, 0x07, 0x03}

// EncodeBC6H writes 16 linear colors, row by row, as one unsigned BC6H block.
// It fits one line through them and keeps the most exact endpoints whose
// difference the format has room for.
func EncodeBC6H(texels *[16][3]float32, block []byte) {
	// Work on the bits of the half floats, which rise evenly with the eye, in
	// the scale the block blends in.
	var points [16][3]float32
	var mean [3]float32
	for i := range texels {
		for c, v := range texels[i] {
			points[i][c] = float32(toHalf(v)) * 64 / 31
			mean[c] += points[i][c] / 16
		}
	}

	// Find the longest axis of the colors by repeated multiplication with
	// their covariance.
	var spread [3][3]float32
	for i := range points {
		for a := range 3 {
			for b := range 3 {
				spread[a][b] += (points[i][a] - mean[a]) * (points[i][b] - mean[b])
			}
		}
	}
	axis := [3]float32{1, 1, 1}
	for range 6 {
		var next [3]float32
		top := float32(0)
		for a := range 3 {
			for b := range 3 {
				next[a] += spread[a][b] * axis[b]
			}
			top = max(top, float32(math.Abs(float64(next[a]))))
		}
		if top == 0 {
			break
		}
		for a := range 3 {
			axis[a] = next[a] / top
		}
	}

	// Start from the outermost colors along it.
	size := axis[0]*axis[0] + axis[1]*axis[1] + axis[2]*axis[2]
	low, high := float32(math.Inf(1)), float32(math.Inf(-1))
	for i := range points {
		along := float32(0)
		for c := range 3 {
			along += (points[i][c] - mean[c]) * axis[c] / size
		}
		low, high = min(low, along), max(high, along)
	}
	var ends [2][3]float32
	for c := range 3 {
		ends[0][c], ends[1][c] = mean[c]+axis[c]*low, mean[c]+axis[c]*high
	}

	// Move the ends to fit the colors best at the steps they take.
	best := float32(math.Inf(1))
	for range 3 {
		number, stored, steps, missed := bc6hFit(&points, &ends)
		if missed < best {
			best = missed
			writeBC6H(block, number, &stored, &steps)
		}
		var aa, ab, bb float32
		var ax, bx [3]float32
		for i, step := range steps {
			b := float32(bc7Weights[2][step]) / 64
			a := 1 - b
			aa, ab, bb = aa+a*a, ab+a*b, bb+b*b
			for c := range 3 {
				ax[c] += a * points[i][c]
				bx[c] += b * points[i][c]
			}
		}
		area := aa*bb - ab*ab
		if area < 1e-4 {
			return
		}
		for c := range 3 {
			ends[0][c] = (ax[c]*bb - bx[c]*ab) / area
			ends[1][c] = (bx[c]*aa - ax[c]*ab) / area
		}
	}
}

// bc6hFit rounds two ends to the most exact mode that holds them and gives
// each point its nearest step between them. missed is the squared error left.
func bc6hFit(points *[16][3]float32, ends *[2][3]float32) (number uint64, stored [2][3]int, steps [16]int, missed float32) {
	// Round the ends.
	for _, number = range bc6hLines {
		mode := bc6hModes[number]
		fits := true
		for c := range 3 {
			for e := range 2 {
				v := min(max(ends[e][c], 0), bc6hTop*64.0/31)
				q := int(v)
				if mode.base < 16 {
					q = min(int(v)>>(16-mode.base), 1<<mode.base-1)
				}
				stored[e][c] = q
			}
			reach := 1 << (mode.deltas[c] - 1)
			// The ends may trade places when written, so both ways must fit.
			if d := stored[1][c] - stored[0][c]; !mode.absolute && (d >= reach || d <= -reach) {
				fits = false
			}
		}
		if fits {
			break
		}
	}

	// Pick each point's step.
	base := bc6hModes[number].base
	var line [16][3]float32
	for s, w := range bc7Weights[2] {
		for c := range 3 {
			line[s][c] = float32((unquantize(stored[0][c], base)*(64-w) + unquantize(stored[1][c], base)*w + 32) >> 6)
		}
	}
	for i := range points {
		near := float32(math.Inf(1))
		for s := range line {
			d0, d1, d2 := points[i][0]-line[s][0], points[i][1]-line[s][1], points[i][2]-line[s][2]
			if d := d0*d0 + d1*d1 + d2*d2; d < near {
				near, steps[i] = d, s
			}
		}
		missed += near
	}
	return number, stored, steps, missed
}

// writeBC6H packs a block of a mode with one line.
func writeBC6H(block []byte, number uint64, stored *[2][3]int, steps *[16]int) {
	// The first texel stores no top bit, so its step lies in the first half.
	ends, flip := *stored, 0
	if steps[0] > 7 {
		ends[0], ends[1], flip = ends[1], ends[0], 15
	}
	mode := bc6hModes[number]
	if !mode.absolute {
		for c := range 3 {
			ends[1][c] = (ends[1][c] - ends[0][c]) & (1<<mode.deltas[c] - 1)
		}
	}

	// Write the mode, the endpoints and the steps.
	var low, high uint64
	at := 0
	put := func(v uint64, count int) {
		if at < 64 {
			low |= v << at
			if at+count > 64 {
				high |= v >> (64 - at)
			}
		} else {
			high |= v << (at - 64)
		}
		at += count
	}
	put(number, 5)
	for _, f := range mode.fields {
		put(uint64(ends[f.end][f.channel]>>f.bit&1), 1)
	}
	for i, step := range steps {
		put(uint64(step^flip), 3+min(i, 1))
	}
	binary.LittleEndian.PutUint64(block, low)
	binary.LittleEndian.PutUint64(block[8:], high)
}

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
