package texture

import "math/bits"

// BC7 tables, from the BPTC format specification.

// bc7Partitions2 holds each two subset partition's subset bit per texel.
var bc7Partitions2 = [64]uint16{
	0xcccc, 0x8888, 0xeeee, 0xecc8, 0xc880, 0xfeec, 0xfec8, 0xec80,
	0xc800, 0xffec, 0xfe80, 0xe800, 0xffe8, 0xff00, 0xfff0, 0xf000,
	0xf710, 0x008e, 0x7100, 0x08ce, 0x008c, 0x7310, 0x3100, 0x8cce,
	0x088c, 0x3110, 0x6666, 0x366c, 0x17e8, 0x0ff0, 0x718e, 0x399c,
	0xaaaa, 0xf0f0, 0x5a5a, 0x33cc, 0x3c3c, 0x55aa, 0x9696, 0xa55a,
	0x73ce, 0x13c8, 0x324c, 0x3bdc, 0x6996, 0xc33c, 0x9966, 0x0660,
	0x0272, 0x04e4, 0x4e40, 0x2720, 0xc936, 0x936c, 0x39c6, 0x639c,
	0x9336, 0x9cc6, 0x817e, 0xe718, 0xccf0, 0x0fcc, 0x7744, 0xee22,
}

// bc7Anchors2 is each two subset partition's second subset anchor texel.
var bc7Anchors2 = [64]uint8{
	15, 15, 15, 15, 15, 15, 15, 15, 15, 15, 15, 15, 15, 15, 15, 15,
	15, 2, 8, 2, 2, 8, 8, 15, 2, 8, 2, 2, 8, 8, 2, 2,
	15, 15, 6, 8, 2, 8, 15, 15, 2, 8, 2, 2, 2, 15, 15, 6,
	6, 2, 6, 8, 15, 15, 2, 2, 15, 15, 15, 15, 15, 2, 2, 15,
}

// bc7Partitions3 holds each three subset partition's two subset bits per
// texel.
var bc7Partitions3 = [64]uint32{
	0xaa685050, 0x6a5a5040, 0x5a5a4200, 0x5450a0a8, 0xa5a50000, 0xa0a05050, 0x5555a0a0, 0x5a5a5050,
	0xaa550000, 0xaa555500, 0xaaaa5500, 0x90909090, 0x94949494, 0xa4a4a4a4, 0xa9a59450, 0x2a0a4250,
	0xa5945040, 0x0a425054, 0xa5a5a500, 0x55a0a0a0, 0xa8a85454, 0x6a6a4040, 0xa4a45000, 0x1a1a0500,
	0x0050a4a4, 0xaaa59090, 0x14696914, 0x69691400, 0xa08585a0, 0xaa821414, 0x50a4a450, 0x6a5a0200,
	0xa9a58000, 0x5090a0a8, 0xa8a09050, 0x24242424, 0x00aa5500, 0x24924924, 0x24499224, 0x50a50a50,
	0x500aa550, 0xaaaa4444, 0x66660000, 0xa5a0a5a0, 0x50a050a0, 0x69286928, 0x44aaaa44, 0x66666600,
	0xaa444444, 0x54a854a8, 0x95809580, 0x96969600, 0xa85454a8, 0x80959580, 0xaa141414, 0x96960000,
	0xaaaa1414, 0xa05050a0, 0xa0a5a5a0, 0x96000000, 0x40804080, 0xa9a8a9a8, 0xaaaaaa44, 0x2a4a5254,
}

// bc7Anchors3 is each three subset partition's anchor texel for subsets one
// and two.
var bc7Anchors3 = [2][64]uint8{
	{
		3, 3, 15, 15, 8, 3, 15, 15, 8, 8, 6, 6, 6, 5, 3, 3,
		3, 3, 8, 15, 3, 3, 6, 10, 5, 8, 8, 6, 8, 5, 15, 15,
		8, 15, 3, 5, 6, 10, 8, 15, 15, 3, 15, 5, 15, 15, 15, 15,
		3, 15, 5, 5, 5, 8, 5, 10, 5, 10, 8, 13, 15, 12, 3, 3,
	},
	{
		15, 8, 8, 3, 15, 15, 3, 8, 15, 15, 15, 15, 15, 15, 15, 8,
		15, 8, 15, 3, 15, 8, 15, 8, 3, 15, 6, 10, 15, 15, 10, 8,
		15, 3, 15, 10, 10, 8, 9, 10, 6, 15, 8, 15, 3, 6, 6, 8,
		15, 3, 15, 15, 15, 15, 15, 15, 15, 15, 15, 15, 3, 15, 15, 8,
	},
}

// bc7Weights are the interpolation weights out of 64 for 2, 3 and 4 bit
// indexes.
var bc7Weights = [3][]int{
	{0, 21, 43, 64},
	{0, 9, 18, 27, 37, 46, 55, 64},
	{0, 4, 9, 13, 17, 21, 26, 30, 34, 38, 43, 47, 51, 55, 60, 64},
}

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
	// indexBits are the widths of the primary and secondary indexes.
	indexBits [2]int
}

// bc7Modes are the eight BC7 modes.
var bc7Modes = [8]bc7Mode{
	{3, 4, 0, 0, 4, 0, 1, false, [2]int{3, 0}},
	{2, 6, 0, 0, 6, 0, 1, true, [2]int{3, 0}},
	{3, 6, 0, 0, 5, 0, 0, false, [2]int{2, 0}},
	{2, 6, 0, 0, 7, 0, 1, false, [2]int{2, 0}},
	{1, 0, 2, 1, 5, 6, 0, false, [2]int{2, 3}},
	{1, 0, 2, 0, 7, 8, 0, false, [2]int{2, 2}},
	{1, 0, 0, 0, 7, 7, 1, false, [2]int{4, 0}},
	{2, 6, 0, 0, 5, 5, 1, false, [2]int{2, 0}},
}

// bptcSubset returns the subset a texel of a partitioned block belongs to, and
// that subset's anchor: the texel whose index is stored one bit short.
func bptcSubset(subsets, partition, texel int) (int, int) {
	switch subsets {
	case 2:
		if bc7Partitions2[partition]>>texel&1 != 0 {
			return 1, int(bc7Anchors2[partition])
		}
	case 3:
		if subset := int(bc7Partitions3[partition] >> (2 * texel) & 3); subset != 0 {
			return subset, int(bc7Anchors3[subset-1][partition])
		}
	}
	return 0, 0
}

// bc7Reader reads the fields of a 16 byte block, low bits first.
type bc7Reader struct {
	// block is the block's bytes.
	block []byte
	// at is the offset of the next bit.
	at int
}

// read reads the next count bits.
func (r *bc7Reader) read(count int) int {
	value := 0
	for i := range count {
		value |= int(r.block[r.at>>3]>>(r.at&7)&1) << i
		r.at++
	}
	return value
}

// bc7Endpoints are the ends of each subset's line through color space, the
// pairs in turn, by channel.
type bc7Endpoints [4][6]int

// readEndpoints reads a block's endpoints, widened to 8 bits.
func (m *bc7Mode) readEndpoints(r *bc7Reader) bc7Endpoints {
	// The channels follow one another. Alpha stays opaque in a mode without it.
	var ends bc7Endpoints
	count := 2 * m.subsets
	for c := range 3 {
		for e := range count {
			ends[c][e] = r.read(m.colorBits)
		}
	}
	for e := range count {
		ends[3][e] = 255
		if m.alphaBits != 0 {
			ends[3][e] = r.read(m.alphaBits)
		}
	}

	// The p-bits come next, one per endpoint or one per subset.
	var pBits [6]int
	if m.pBits != 0 {
		for s := range m.subsets {
			pBits[2*s] = r.read(1)
			pBits[2*s+1] = pBits[2*s]
			if !m.shared {
				pBits[2*s+1] = r.read(1)
			}
		}
	}

	// Append each endpoint's p-bit to its channels, then widen them.
	for e := range count {
		for c := range 3 {
			ends[c][e] = int(expand(ends[c][e]<<m.pBits|pBits[e], m.colorBits+m.pBits))
		}
		if m.alphaBits != 0 {
			ends[3][e] = int(expand(ends[3][e]<<m.pBits|pBits[e], m.alphaBits+m.pBits))
		}
	}
	return ends
}

// decodeBC7 decodes a BC7 block. A block with no mode decodes to
// transparent black, as the specification says.
func decodeBC7(block []byte, texels *[64]byte) {
	// The mode is the number of zero bits before the first one.
	number := bits.TrailingZeros8(block[0])
	if number == len(bc7Modes) {
		*texels = [64]byte{}
		return
	}
	mode := &bc7Modes[number]

	// Read the partition, the rotation, the index selection and the endpoints.
	r := &bc7Reader{block: block, at: number + 1}
	partition := r.read(mode.partitionBits)
	rotation := r.read(mode.rotationBits)
	selection := r.read(mode.selectionBits)
	ends := mode.readEndpoints(r)

	// Modes 4 and 5 carry a second index set, which follows the first. Each
	// set is a bit short of 16 whole indexes, at the block's one anchor.
	first, second := mode.indexBits[0], mode.indexBits[1]
	alpha := &bc7Reader{block: block, at: r.at + 16*first - 1}
	for t := range 16 {
		// Read the texel's weights, one bit shorter at its subset's anchor.
		subset, anchor := bptcSubset(mode.subsets, partition, t)
		short := 0
		if t == anchor {
			short = 1
		}
		colorWeight := bc7Weights[first-2][r.read(first-short)]
		alphaWeight := colorWeight
		if second != 0 {
			alphaWeight = bc7Weights[second-2][alpha.read(second-short)]
		}

		// The selection bit swaps which index set drives color and alpha.
		if selection != 0 {
			colorWeight, alphaWeight = alphaWeight, colorWeight
		}

		// Interpolate between the subset's endpoints.
		texel := texels[t*4 : t*4+4]
		for c := range 4 {
			weight := colorWeight
			if c == 3 {
				weight = alphaWeight
			}
			texel[c] = byte(blend(ends[c][2*subset], ends[c][2*subset+1], weight))
		}

		// Rotation swaps alpha with red, green or blue.
		if rotation != 0 {
			texel[3], texel[rotation-1] = texel[rotation-1], texel[3]
		}
	}
}

// blend returns the point weight 64ths of the way from a to b.
func blend(a, b, weight int) int {
	return (a*(64-weight) + b*weight + 32) >> 6
}
