package texture

import "math/bits"

// bc7Mode is one BC7 mode's layout, in the order its fields are stored.
type bc7Mode struct {
	// subsets counts the endpoint pairs, one to three.
	subsets int
	// partitionBits is the width of the partition number.
	partitionBits int
	// rotationBits is the width of the channel rotation.
	rotationBits int
	// selectionBits is the width of the index selection bit.
	selectionBits int
	// colorBits is the width of each color endpoint channel.
	colorBits int
	// alphaBits is the width of each alpha endpoint, or zero for opaque.
	alphaBits int
	// pBits is 1 when each endpoint gains a low p-bit.
	pBits int
	// shared reports one p-bit per subset rather than per endpoint.
	shared bool
	// indexBits is the width of an index.
	indexBits int
	// secondBits is the width of an index of the second set, or zero for none.
	secondBits int
}

// bc7Modes are the eight BC7 modes, from the BPTC format specification.
var bc7Modes = [8]bc7Mode{
	{3, 4, 0, 0, 4, 0, 1, false, 3, 0},
	{2, 6, 0, 0, 6, 0, 1, true, 3, 0},
	{3, 6, 0, 0, 5, 0, 0, false, 2, 0},
	{2, 6, 0, 0, 7, 0, 1, false, 2, 0},
	{1, 0, 2, 1, 5, 6, 0, false, 2, 3},
	{1, 0, 2, 0, 7, 8, 0, false, 2, 2},
	{1, 0, 0, 0, 7, 7, 1, false, 4, 0},
	{2, 6, 0, 0, 5, 5, 1, false, 2, 0},
}

// decodeBC7 decodes a BC7 block. A block with no mode decodes to
// transparent black, as the specification says.
func decodeBC7(block []byte, texels *[64]byte) {
	// The mode is the number of zero bits before the first one. Its
	// partition, rotation and index selection follow in order.
	mode := bits.TrailingZeros8(block[0])
	if mode == len(bc7Modes) {
		*texels = [64]byte{}
		return
	}
	m, stored := &bc7Modes[mode], readBits(block)
	stored.take(mode + 1)
	partition, rotation, selection := stored.take(m.partitionBits), stored.take(m.rotationBits), stored.take(m.selectionBits)

	// Read the endpoints channel by channel, each subset's pair in turn.
	var ends [4][6]int
	widths := [4]int{m.colorBits, m.colorBits, m.colorBits, m.alphaBits}
	for c, width := range widths {
		for e := range 2 * m.subsets {
			ends[c][e] = stored.take(width)
		}
	}

	// Append the p-bits, one per endpoint or one per subset, then widen. Alpha
	// is opaque in a mode without it.
	pBit := 0
	for e := range 2 * m.subsets {
		if e%2 == 0 || !m.shared {
			pBit = stored.take(m.pBits)
		}
		for c, width := range widths {
			ends[c][e] = int(expand(ends[c][e]<<m.pBits|pBit, width+m.pBits))
		}
		if m.alphaBits == 0 {
			ends[3][e] = 255
		}
	}

	// Modes 4 and 5 carry a second set of indexes, which follows the first.
	second := stored
	second.take(16*m.indexBits - 1)
	for t := range 16 {
		// Weigh color by the texel's index, and alpha by its second one if it
		// has one, unless the selection bit swaps them.
		subset, short := subsetOf(m.subsets, partition, t)
		color := weights[m.indexBits-2][stored.take(m.indexBits-short)]
		alpha := color
		if m.secondBits != 0 {
			alpha = weights[m.secondBits-2][second.take(m.secondBits-short)]
		}
		if selection != 0 {
			color, alpha = alpha, color
		}

		// Interpolate between the subset's endpoints.
		texel := texels[t*4 : t*4+4]
		for c, weight := range [4]int{color, color, color, alpha} {
			texel[c] = byte((ends[c][2*subset]*(64-weight) + ends[c][2*subset+1]*weight + 32) >> 6)
		}

		// Rotation swaps alpha with red, green or blue.
		if rotation != 0 {
			texel[3], texel[rotation-1] = texel[rotation-1], texel[3]
		}
	}
}
