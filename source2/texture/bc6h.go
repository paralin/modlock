package texture

import (
	"encoding/binary"
	"strconv"
	"strings"
)

// bc6hMode is one of the ways a BC6H block stores its endpoints. The game's
// textures are all of the unsigned kind.
type bc6hMode struct {
	// base is the bits of the first endpoint.
	base int
	// deltas is the bits of the others, by channel.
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
	0x00: {
		base: 10, deltas: [3]int{5, 5, 5}, regions: 2,
		layout: "gy4 by4 bz4 rw0-9 gw0-9 bw0-9 rx0-4 gz4 gy0-3 gx0-4 bz0 gz0-3 bx0-4 bz1 by0-3 ry0-4 bz2 rz0-4 bz3",
	},
	0x01: {
		base: 7, deltas: [3]int{6, 6, 6}, regions: 2,
		layout: "gy5 gz4 gz5 rw0-6 bz0 bz1 by4 gw0-6 by5 bz2 gy4 bw0-6 bz3 bz5 bz4 rx0-5 gy0-3 gx0-5 gz0-3 bx0-5 by0-3 ry0-5 rz0-5",
	},
	0x02: {
		base: 11, deltas: [3]int{5, 4, 4}, regions: 2,
		layout: "rw0-9 gw0-9 bw0-9 rx0-4 rw10 gy0-3 gx0-3 gw10 bz0 gz0-3 bx0-3 bw10 bz1 by0-3 ry0-4 bz2 rz0-4 bz3",
	},
	0x06: {
		base: 11, deltas: [3]int{4, 5, 4}, regions: 2,
		layout: "rw0-9 gw0-9 bw0-9 rx0-3 rw10 gz4 gy0-3 gx0-4 gw10 gz0-3 bx0-3 bw10 bz1 by0-3 ry0-3 bz0 bz2 rz0-3 gy4 bz3",
	},
	0x0a: {
		base: 11, deltas: [3]int{4, 4, 5}, regions: 2,
		layout: "rw0-9 gw0-9 bw0-9 rx0-3 rw10 by4 gy0-3 gx0-3 gw10 bz0 gz0-3 bx0-4 bw10 by0-3 ry0-3 bz1 bz2 rz0-3 bz4 bz3",
	},
	0x0e: {
		base: 9, deltas: [3]int{5, 5, 5}, regions: 2,
		layout: "rw0-8 by4 gw0-8 gy4 bw0-8 bz4 rx0-4 gz4 gy0-3 gx0-4 bz0 gz0-3 bx0-4 bz1 by0-3 ry0-4 bz2 rz0-4 bz3",
	},
	0x12: {
		base: 8, deltas: [3]int{6, 5, 5}, regions: 2,
		layout: "rw0-7 gz4 by4 gw0-7 bz2 gy4 bw0-7 bz3 bz4 rx0-5 gy0-3 gx0-4 bz0 gz0-3 bx0-4 bz1 by0-3 ry0-5 rz0-5",
	},
	0x16: {
		base: 8, deltas: [3]int{5, 6, 5}, regions: 2,
		layout: "rw0-7 bz0 by4 gw0-7 gy5 gy4 bw0-7 gz5 bz4 rx0-4 gz4 gy0-3 gx0-5 gz0-3 bx0-4 bz1 by0-3 ry0-4 bz2 rz0-4 bz3",
	},
	0x1a: {
		base: 8, deltas: [3]int{5, 5, 6}, regions: 2,
		layout: "rw0-7 bz1 by4 gw0-7 by5 gy4 bw0-7 bz5 bz4 rx0-4 gz4 gy0-3 gx0-4 bz0 gz0-3 bx0-5 by0-3 ry0-4 bz2 rz0-4 bz3",
	},
	0x1e: {
		base: 6, deltas: [3]int{6, 6, 6}, regions: 2, absolute: true,
		layout: "rw0-5 gz4 bz0 bz1 by4 gw0-5 gy5 by5 bz2 gy4 bw0-5 gz5 bz3 bz5 bz4 rx0-5 gy0-3 gx0-5 gz0-3 bx0-5 by0-3 ry0-5 rz0-5",
	},
	0x03: {
		base: 10, deltas: [3]int{10, 10, 10}, regions: 1, absolute: true,
		layout: "rw0-9 gw0-9 bw0-9 rx0-9 gx0-9 bx0-9",
	},
	0x07: {
		base: 11, deltas: [3]int{9, 9, 9}, regions: 1,
		layout: "rw0-9 gw0-9 bw0-9 rx0-8 rw10 gx0-8 gw10 bx0-8 bw10",
	},
	0x0b: {
		base: 12, deltas: [3]int{8, 8, 8}, regions: 1,
		layout: "rw0-9 gw0-9 bw0-9 rx0-7 rw11-10 gx0-7 gw11-10 bx0-7 bw11-10",
	},
	0x0f: {
		base: 16, deltas: [3]int{4, 4, 4}, regions: 1,
		layout: "rw0-9 gw0-9 bw0-9 rx0-3 rw15-10 gx0-3 gw15-10 bx0-3 bw15-10",
	},
}

func init() {
	for _, mode := range bc6hModes {
		mode.fields = parseLayout(mode.layout)
	}
}

// parseLayout expands a mode's layout, bit by bit.
func parseLayout(layout string) []bc6hField {
	var fields []bc6hField
	for _, run := range strings.Fields(layout) {
		// A run names its channel, its end, and a bit or a range either way.
		field := bc6hField{
			channel: uint8(strings.IndexByte("rgb", run[0])),
			end:     uint8(strings.IndexByte("wxyz", run[1])),
		}
		first, last, ranged := strings.Cut(run[2:], "-")
		from, _ := strconv.Atoi(first)
		to := from
		if ranged {
			to, _ = strconv.Atoi(last)
		}

		// Add a field for each bit in the order it is stored.
		step := 1
		if to < from {
			step = -1
		}
		for bit := from; bit != to+step; bit += step {
			field.bit = uint8(bit)
			fields = append(fields, field)
		}
	}
	return fields
}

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

	// Gather the endpoints, then the partition of a block with two regions.
	var ends [3][4]int
	for _, f := range mode.fields {
		ends[f.channel][f.end] |= take(1) << f.bit
	}
	partition := 0
	if mode.regions == 2 {
		partition = take(5)
	}
	mode.widen(&ends)

	// Blend each texel between its region's two. A region's anchor stores one
	// bit less.
	size, weights := uint(4), bc7Weights[2]
	if mode.regions == 2 {
		size, weights = 3, bc7Weights[1]
	}
	for i := range texels {
		region, anchor := bptcSubset(mode.regions, partition, i)
		count := size
		if i == anchor {
			count--
		}
		weight := weights[take(count)]
		for c := range 3 {
			color := blend(ends[c][region*2], ends[c][region*2+1], weight)
			texels[i][c] = halfFloat(uint16(color * 31 >> 6))
		}
	}
}

// widen turns a block's stored endpoints into the 16-bit ones it blends,
// adding the differences to the first.
func (m *bc6hMode) widen(ends *[3][4]int) {
	for c := range ends {
		first := ends[c][0]
		for e := range ends[c][:m.regions*2] {
			// A difference is signed, and wraps within the first's bits.
			if e > 0 && !m.absolute {
				size := m.deltas[c]
				delta := ends[c][e]
				if delta>>(size-1) != 0 {
					delta -= 1 << size
				}
				ends[c][e] = (first + delta) & (1<<m.base - 1)
			}
			ends[c][e] = unquantize(ends[c][e], m.base)
		}
	}
}
