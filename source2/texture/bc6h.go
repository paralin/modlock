package texture

import (
	"math"
	"strconv"
	"strings"
)

// bc6hMode is one of the ways a BC6H block stores its endpoints. The game's
// textures are all of the unsigned kind.
type bc6hMode struct {
	// base is the bits of the first endpoint.
	base int
	// deltas is the bits of the other endpoints, by channel.
	deltas [3]int
	// regions is how many lines through color space the block has.
	regions int
	// absolute marks a mode whose other endpoints are not differences.
	absolute bool
	// fields is where each bit after the mode goes, in order.
	fields []bc6hField
}

// bc6hField is where one stored bit goes.
type bc6hField struct {
	// channel is the bit's color channel.
	channel int
	// end is the bit's endpoint, counted from the first region's first.
	end int
	// bit is the bit's place in the endpoint.
	bit int
}

// newBC6HMode returns the mode with endpoints of so many bits. layout names
// where each bit after the mode goes, in order: a channel r, g or b, an
// endpoint w, x, y or z, and the bits, first to last. Only a block with two
// regions has the endpoints y and z, and only endpoints as wide as the first
// are not differences from it.
func newBC6HMode(base, red, green, blue int, layout string) *bc6hMode {
	// Describe the endpoints.
	mode := &bc6hMode{base: base, deltas: [3]int{red, green, blue}, regions: 1, absolute: base == red}
	if strings.Contains(layout, "y") {
		mode.regions = 2
	}

	// Place each run of bits, which may count down.
	for run := range strings.FieldsSeq(layout) {
		first, last, ranged := strings.Cut(run[2:], "-")
		bit, _ := strconv.Atoi(first)
		to, step := bit, 1
		if ranged {
			to, _ = strconv.Atoi(last)
		}
		if to < bit {
			step = -1
		}
		for ; bit != to+step; bit += step {
			mode.fields = append(mode.fields, bc6hField{strings.IndexByte("rgb", run[0]), strings.IndexByte("wxyz", run[1]), bit})
		}
	}
	return mode
}

// bc6hModes are the modes by the number that opens a block, from the BPTC
// format specification.
var bc6hModes = map[int]*bc6hMode{
	0x00: newBC6HMode(10, 5, 5, 5, "gy4 by4 bz4 rw0-9 gw0-9 bw0-9 rx0-4 gz4 gy0-3 gx0-4 bz0 gz0-3 bx0-4 bz1 by0-3 ry0-4 "+
		"bz2 rz0-4 bz3"),
	0x01: newBC6HMode(7, 6, 6, 6, "gy5 gz4 gz5 rw0-6 bz0 bz1 by4 gw0-6 by5 bz2 gy4 bw0-6 bz3 bz5 bz4 rx0-5 gy0-3 gx0-5 "+
		"gz0-3 bx0-5 by0-3 ry0-5 rz0-5"),
	0x02: newBC6HMode(11, 5, 4, 4, "rw0-9 gw0-9 bw0-9 rx0-4 rw10 gy0-3 gx0-3 gw10 bz0 gz0-3 bx0-3 bw10 bz1 by0-3 ry0-4 "+
		"bz2 rz0-4 bz3"),
	0x06: newBC6HMode(11, 4, 5, 4, "rw0-9 gw0-9 bw0-9 rx0-3 rw10 gz4 gy0-3 gx0-4 gw10 gz0-3 bx0-3 bw10 bz1 by0-3 ry0-3 "+
		"bz0 bz2 rz0-3 gy4 bz3"),
	0x0a: newBC6HMode(11, 4, 4, 5, "rw0-9 gw0-9 bw0-9 rx0-3 rw10 by4 gy0-3 gx0-3 gw10 bz0 gz0-3 bx0-4 bw10 by0-3 ry0-3 "+
		"bz1 bz2 rz0-3 bz4 bz3"),
	0x0e: newBC6HMode(9, 5, 5, 5, "rw0-8 by4 gw0-8 gy4 bw0-8 bz4 rx0-4 gz4 gy0-3 gx0-4 bz0 gz0-3 bx0-4 bz1 by0-3 ry0-4 "+
		"bz2 rz0-4 bz3"),
	0x12: newBC6HMode(8, 6, 5, 5, "rw0-7 gz4 by4 gw0-7 bz2 gy4 bw0-7 bz3 bz4 rx0-5 gy0-3 gx0-4 bz0 gz0-3 bx0-4 bz1 "+
		"by0-3 ry0-5 rz0-5"),
	0x16: newBC6HMode(8, 5, 6, 5, "rw0-7 bz0 by4 gw0-7 gy5 gy4 bw0-7 gz5 bz4 rx0-4 gz4 gy0-3 gx0-5 gz0-3 bx0-4 bz1 "+
		"by0-3 ry0-4 bz2 rz0-4 bz3"),
	0x1a: newBC6HMode(8, 5, 5, 6, "rw0-7 bz1 by4 gw0-7 by5 gy4 bw0-7 bz5 bz4 rx0-4 gz4 gy0-3 gx0-4 bz0 gz0-3 bx0-5 "+
		"by0-3 ry0-4 bz2 rz0-4 bz3"),
	0x1e: newBC6HMode(6, 6, 6, 6, "rw0-5 gz4 bz0 bz1 by4 gw0-5 gy5 by5 bz2 gy4 bw0-5 gz5 bz3 bz5 bz4 rx0-5 gy0-3 gx0-5 "+
		"gz0-3 bx0-5 by0-3 ry0-5 rz0-5"),
	0x03: newBC6HMode(10, 10, 10, 10, "rw0-9 gw0-9 bw0-9 rx0-9 gx0-9 bx0-9"),
	0x07: newBC6HMode(11, 9, 9, 9, "rw0-9 gw0-9 bw0-9 rx0-8 rw10 gx0-8 gw10 bx0-8 bw10"),
	0x0b: newBC6HMode(12, 8, 8, 8, "rw0-9 gw0-9 bw0-9 rx0-7 rw11-10 gx0-7 gw11-10 bx0-7 bw11-10"),
	0x0f: newBC6HMode(16, 4, 4, 4, "rw0-9 gw0-9 bw0-9 rx0-3 rw15-10 gx0-3 gw15-10 bx0-3 bw15-10"),
}

// bc6hLines are the modes with one line through color space, the most exact
// endpoints first.
var bc6hLines = [4]int{0x0f, 0x0b, 0x07, 0x03}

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
	stored := readBits(block)
	number := stored.take(2)
	if number > 1 {
		number |= stored.take(3) << 2
	}
	mode := bc6hModes[number]
	if mode == nil {
		*texels = [16][3]float32{}
		return
	}

	// Gather the endpoints, and add the differences to the first.
	var ends [3][4]int
	for _, f := range mode.fields {
		ends[f.channel][f.end] |= stored.take(1) << f.bit
	}
	for c := range ends {
		first, sign := ends[c][0], 1<<(mode.deltas[c]-1)
		for e, end := range ends[c][:mode.regions*2] {
			if e > 0 && !mode.absolute {
				end = (first + (end ^ sign) - sign) & (1<<mode.base - 1)
			}
			ends[c][e] = unquantize(end, mode.base)
		}
	}

	// Blend each texel between its region's two. Two regions leave room for
	// their partition but for a bit less in each index.
	partition, size := 0, 4
	if mode.regions == 2 {
		partition, size = stored.take(5), 3
	}
	for i := range texels {
		region, short := subsetOf(mode.regions, partition, i)
		w := weights[size-2][stored.take(size-short)]
		for c := range ends {
			blend := (ends[c][region*2]*(64-w) + ends[c][region*2+1]*w + 32) >> 6
			texels[i][c] = halfFloat(blend * 31 >> 6)
		}
	}
}

// EncodeBC6H writes 16 linear colors, row by row, as one unsigned BC6H block.
// It fits one line through them and keeps the most exact endpoints whose
// difference the format has room for.
func EncodeBC6H(texels *[16][3]float32, block []byte) {
	// Work on the bits of the half floats, which rise evenly with the eye, in
	// the scale the block blends in.
	var points [16][3]float32
	for i := range texels {
		for c, v := range texels[i] {
			points[i][c] = float32(toHalf(v)) * 64 / 31
		}
	}

	// Move the ends to fit the colors best at the steps they take.
	ends := outermost(&points)
	best := float32(math.Inf(1))
	for range 3 {
		line, missed := fitLine(&points, &ends)
		if missed < best {
			best = missed
			line.write(block)
		}
		if !line.refit(&points, &ends) {
			return
		}
	}
}

// outermost returns the ends of the line through points along their longest
// axis, as far out as the outermost of them.
func outermost(points *[16][3]float32) [2][3]float32 {
	// Find the points' mean and covariance.
	var mean [3]float32
	for i := range points {
		for c := range mean {
			mean[c] += points[i][c] / 16
		}
	}
	var spread [3][3]float32
	for i := range points {
		for a := range 3 {
			for b := range 3 {
				spread[a][b] += (points[i][a] - mean[a]) * (points[i][b] - mean[b])
			}
		}
	}

	// Find the longest axis by repeated multiplication with the covariance.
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

	// Measure how far along it the points reach.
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
	return ends
}

// bc6hLine is a block of one line through color space.
type bc6hLine struct {
	// number is the mode's number.
	number int
	// ends are the endpoints, rounded to the mode's first width.
	ends [2][3]int
	// steps is how far along the line each texel lies, out of 15.
	steps [16]int
}

// fitLine rounds two ends to the most exact mode that holds them, gives each
// point its nearest step between them, and returns the squared error left.
func fitLine(points *[16][3]float32, ends *[2][3]float32) (line bc6hLine, missed float32) {
	// Round the ends. They may trade places when written, so their difference
	// must fit both ways.
	var base int
	for _, line.number = range bc6hLines {
		mode := bc6hModes[line.number]
		base = mode.base
		fits := true
		for c := range 3 {
			for e := range 2 {
				v := min(max(ends[e][c], 0), bc6hTop*64.0/31)
				line.ends[e][c] = min(int(v)>>(16-base), 1<<base-1)
			}
			reach, delta := 1<<(mode.deltas[c]-1), line.ends[1][c]-line.ends[0][c]
			fits = fits && (mode.absolute || -reach < delta && delta < reach)
		}
		if fits {
			break
		}
	}

	// Find the color of each step.
	var colors [16][3]float32
	for s, w := range weights[2] {
		for c := range 3 {
			blend := unquantize(line.ends[0][c], base)*(64-w) + unquantize(line.ends[1][c], base)*w
			colors[s][c] = float32((blend + 32) >> 6)
		}
	}

	// Pick each point's nearest.
	for i := range points {
		near := float32(math.Inf(1))
		for s := range colors {
			d0, d1, d2 := points[i][0]-colors[s][0], points[i][1]-colors[s][1], points[i][2]-colors[s][2]
			if d := d0*d0 + d1*d1 + d2*d2; d < near {
				near, line.steps[i] = d, s
			}
		}
		missed += near
	}
	return line, missed
}

// refit moves ends to where points fit best at the steps the line gives them,
// by least squares. It reports false when every point has the same step, which
// leaves nothing to fit.
func (l *bc6hLine) refit(points *[16][3]float32, ends *[2][3]float32) bool {
	// Sum the products of each point's share of both ends, and with its color.
	var aa, ab, bb float32
	var ax, bx [3]float32
	for i, step := range l.steps {
		b := float32(weights[2][step]) / 64
		a := 1 - b
		aa, ab, bb = aa+a*a, ab+a*b, bb+b*b
		for c := range 3 {
			ax[c] += a * points[i][c]
			bx[c] += b * points[i][c]
		}
	}

	// Solve for the ends.
	area := aa*bb - ab*ab
	if area < 1e-4 {
		return false
	}
	for c := range 3 {
		ends[0][c] = (ax[c]*bb - bx[c]*ab) / area
		ends[1][c] = (bx[c]*aa - ax[c]*ab) / area
	}
	return true
}

// write packs the line as a block.
func (l *bc6hLine) write(block []byte) {
	// The first texel stores no top bit, so its step lies in the first half.
	ends, flip := l.ends, 0
	if l.steps[0] > 7 {
		ends[0], ends[1], flip = ends[1], ends[0], 15
	}
	mode := bc6hModes[l.number]
	if !mode.absolute {
		for c := range 3 {
			ends[1][c] = (ends[1][c] - ends[0][c]) & (1<<mode.deltas[c] - 1)
		}
	}

	// Write the mode, the endpoints and the steps.
	var out blockBits
	out.put(uint64(l.number), 5)
	for _, f := range mode.fields {
		out.put(uint64(ends[f.end][f.channel]>>f.bit&1), 1)
	}
	for i, step := range l.steps {
		out.put(uint64(step^flip), 3+min(i, 1))
	}
	out.write(block)
}

// halfFloat returns the value of a half float that is not negative.
func halfFloat(h int) float32 {
	exponent, fraction := h>>10, h&0x3ff
	switch exponent {
	case 31:
		return float32(math.Inf(1))
	case 0:
		return float32(fraction) / (1 << 24)
	default:
		return math.Float32frombits(uint32((exponent+112)<<23 | fraction<<13))
	}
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
	return min(uint16((math.Float32bits(v)+1<<12)>>13-112<<10), bc6hTop)
}
