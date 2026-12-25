package texture

import (
	"encoding/binary"
	"math"
)

// bc6hLines are the modes with one line through color space, the most exact
// endpoints first.
var bc6hLines = []uint64{0x0f, 0x0b, 0x07, 0x03}

// colors are a block's texels in the scale the block blends in.
type colors [16][3]float32

// EncodeBC6H writes 16 linear colors, row by row, as one unsigned BC6H block.
// It fits one line through them and keeps the most exact endpoints whose
// difference the format has room for.
func EncodeBC6H(texels *[16][3]float32, block []byte) {
	// Work on the bits of the half floats, which rise evenly with the eye, in
	// the scale the block blends in.
	var points colors
	var mean [3]float32
	for i := range texels {
		for c, v := range texels[i] {
			points[i][c] = float32(toHalf(v)) * 64 / 31
			mean[c] += points[i][c] / 16
		}
	}
	axis := points.axis(&mean)
	ends := points.span(&mean, &axis)

	// Move the ends to fit the colors best at the steps they take.
	best := float32(math.Inf(1))
	for range 3 {
		number, stored, steps, missed := bc6hFit(&points, &ends)
		if missed < best {
			best = missed
			writeBC6H(block, number, &stored, &steps)
		}
		if !points.refit(&steps, &ends) {
			return
		}
	}
}

// axis returns the longest axis of the colors around their mean, found by
// repeated multiplication with their covariance.
func (p *colors) axis(mean *[3]float32) [3]float32 {
	// Sum the covariance.
	var spread [3][3]float32
	for i := range p {
		for a := range 3 {
			for b := range 3 {
				spread[a][b] += (p[i][a] - mean[a]) * (p[i][b] - mean[b])
			}
		}
	}

	// Each multiplication turns the axis toward the longest. Colors that are
	// all alike have none.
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
	return axis
}

// span returns the ends of the line along axis that the outermost colors
// reach.
func (p *colors) span(mean, axis *[3]float32) [2][3]float32 {
	// Find how far the colors reach each way.
	size := axis[0]*axis[0] + axis[1]*axis[1] + axis[2]*axis[2]
	low, high := float32(math.Inf(1)), float32(math.Inf(-1))
	for i := range p {
		along := float32(0)
		for c := range 3 {
			along += (p[i][c] - mean[c]) * axis[c] / size
		}
		low, high = min(low, along), max(high, along)
	}

	// Put the ends there.
	var ends [2][3]float32
	for c := range 3 {
		ends[0][c], ends[1][c] = mean[c]+axis[c]*low, mean[c]+axis[c]*high
	}
	return ends
}

// refit moves the ends to where the colors' steps between them miss least, by
// least squares. It reports false, leaving the ends, when the steps do not
// tell the two apart.
func (p *colors) refit(steps *[16]int, ends *[2][3]float32) bool {
	// Sum how much each end weighs in the colors.
	var aa, ab, bb float32
	var ax, bx [3]float32
	for i, step := range steps {
		b := float32(bc7Weights[2][step]) / 64
		a := 1 - b
		aa, ab, bb = aa+a*a, ab+a*b, bb+b*b
		for c := range 3 {
			ax[c] += a * p[i][c]
			bx[c] += b * p[i][c]
		}
	}

	// Solve for the two.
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

// bc6hFit rounds two ends to the most exact mode that holds them and gives
// each point its nearest step between them. missed is the squared error left.
func bc6hFit(points *colors, ends *[2][3]float32) (number uint64, stored [2][3]int, steps [16]int, missed float32) {
	// Round the ends to the most exact mode with room for their difference.
	for _, number = range bc6hLines {
		var fits bool
		if stored, fits = bc6hModes[number].round(ends); fits {
			break
		}
	}

	// Work out the colors the block can hold.
	base := bc6hModes[number].base
	var line colors
	for s, w := range bc7Weights[2] {
		for c := range 3 {
			line[s][c] = float32(blend(unquantize(stored[0][c], base), unquantize(stored[1][c], base), w))
		}
	}

	// Pick the nearest for each point.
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

// round rounds two ends to the mode's bits, and reports whether it has room for
// their difference.
func (m *bc6hMode) round(ends *[2][3]float32) (stored [2][3]int, fits bool) {
	fits = true
	for c := range 3 {
		// Keep each end's top bits.
		for e := range 2 {
			v := min(max(ends[e][c], 0), bc6hTop*64.0/31)
			q := int(v)
			if m.base < 16 {
				q = min(int(v)>>(16-m.base), 1<<m.base-1)
			}
			stored[e][c] = q
		}

		// The ends may trade places when written, so both ways must fit.
		reach := 1 << (m.deltas[c] - 1)
		if d := stored[1][c] - stored[0][c]; !m.absolute && (d >= reach || d <= -reach) {
			fits = false
		}
	}
	return stored, fits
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
