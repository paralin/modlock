// Package exr writes OpenEXR images of 16 bit floats.
package exr

import (
	"bufio"
	"encoding/binary"
	"math"
	"os"
)

// Write writes an uncompressed OpenEXR image of 16 bit floats. names are
// the channels in alphabetical order, as the format stores them, and at
// returns a texel's value for each.
func Write(path, names string, width, height int, at func(x, y int, out []uint16)) error {
	// Create the file. Its header ends with where each row starts.
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer file.Close()
	out := bufio.NewWriterSize(file, 1<<20)
	_, _ = out.Write(header(names, width, height))

	// Write the rows, each channel whole before the next.
	row := len(names) * 2 * width
	line := make([]byte, 8+row)
	texel := make([]uint16, len(names))
	for y := range height {
		binary.LittleEndian.PutUint32(line, uint32(y))
		binary.LittleEndian.PutUint32(line[4:], uint32(row))
		for x := range width {
			at(x, y, texel)
			for c, v := range texel {
				binary.LittleEndian.PutUint16(line[8+(c*width+x)*2:], v)
			}
		}
		_, _ = out.Write(line)
	}

	// Report a failed close, which can lose what was written.
	if err := out.Flush(); err != nil {
		return err
	}
	return file.Close()
}

// header returns an image's attributes and the offset of each row.
func header(names string, width, height int) []byte {
	// Describe the channels, each of half floats at every texel.
	word := func(b []byte, v uint32) []byte { return binary.LittleEndian.AppendUint32(b, v) }
	var channels []byte
	for _, name := range []byte(names) {
		channels = append(channels, name, 0)
		channels = word(word(word(word(channels, 1), 0), 1), 1)
	}

	// Write the attributes after the format's magic number and version.
	out := []byte{0x76, 0x2f, 0x31, 0x01, 2, 0, 0, 0}
	window := word(word(word(word(nil, 0), 0), uint32(width-1)), uint32(height-1))
	for _, attribute := range []struct {
		name, kind string
		value      []byte
	}{
		{"channels", "chlist", append(channels, 0)},
		{"compression", "compression", []byte{0}},
		{"dataWindow", "box2i", window},
		{"displayWindow", "box2i", window},
		{"lineOrder", "lineOrder", []byte{0}},
		{"pixelAspectRatio", "float", word(nil, math.Float32bits(1))},
		{"screenWindowCenter", "v2f", word(word(nil, 0), 0)},
		{"screenWindowWidth", "float", word(nil, math.Float32bits(1))},
	} {
		out = append(append(append(append(out, attribute.name...), 0), attribute.kind...), 0)
		out = append(word(out, uint32(len(attribute.value))), attribute.value...)
	}
	out = append(out, 0)

	// Write where each row starts, past the offsets themselves.
	row := len(names) * 2 * width
	start := len(out) + 8*height
	for y := range height {
		out = binary.LittleEndian.AppendUint64(out, uint64(start+y*(row+8)))
	}
	return out
}

// Half converts to a 16 bit float.
func Half(f float32) uint16 {
	// Split it into its parts, with the exponent a half float would have.
	bits := math.Float32bits(f)
	sign := uint16(bits >> 16 & 0x8000)
	exponent := int(bits>>23&0xff) - 127 + 15
	mantissa := bits & 0x7fffff

	// Flush what is too small to zero, and keep the rest below infinity.
	switch {
	case exponent <= 0:
		return sign
	case exponent >= 31:
		return sign | 0x7bff
	}
	return sign | uint16((uint32(exponent)<<10|mantissa>>13)+(mantissa>>12&1))
}

// Unhalf converts from a 16 bit float.
func Unhalf(h uint16) float32 {
	// A number without an exponent has no leading one.
	exponent, mantissa := int(h>>10&31), float64(h&1023)
	value := math.Ldexp(mantissa, -24)
	if exponent > 0 {
		value = math.Ldexp(mantissa+1024, exponent-25)
	}
	if h&0x8000 != 0 {
		value = -value
	}
	return float32(value)
}
