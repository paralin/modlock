package lightbake

import (
	"bufio"
	"encoding/binary"
	"math"
	"os"
)

// writeEXR writes an uncompressed OpenEXR image of 16 bit floats. names are
// the channels in alphabetical order, as the format stores them, and at
// returns a texel's value for each.
func writeEXR(path, names string, width, height int, at func(x, y int, out []uint16)) error {
	// Encode the header's values.
	header := []byte{0x76, 0x2f, 0x31, 0x01, 2, 0, 0, 0}
	word := func(b []byte, v uint32) []byte { return binary.LittleEndian.AppendUint32(b, v) }
	attribute := func(name, kind string, value []byte) {
		header = append(append(append(append(header, name...), 0), kind...), 0)
		header = append(word(header, uint32(len(value))), value...)
	}
	var channels []byte
	for _, name := range []byte(names) {
		channels = append(channels, name, 0)
		channels = word(word(word(word(channels, 1), 0), 1), 1)
	}

	// Name each value in the header.
	window := word(word(word(word(nil, 0), 0), uint32(width-1)), uint32(height-1))
	attribute("channels", "chlist", append(channels, 0))
	attribute("compression", "compression", []byte{0})
	attribute("dataWindow", "box2i", window)
	attribute("displayWindow", "box2i", window)

	// Add those the format requires but no reader here uses.
	attribute("lineOrder", "lineOrder", []byte{0})
	attribute("pixelAspectRatio", "float", word(nil, math.Float32bits(1)))
	attribute("screenWindowCenter", "v2f", word(word(nil, 0), 0))
	attribute("screenWindowWidth", "float", word(nil, math.Float32bits(1)))
	header = append(header, 0)

	// Write where each row starts.
	row := len(names) * 2 * width
	start := len(header) + 8*height
	for y := range height {
		header = binary.LittleEndian.AppendUint64(header, uint64(start+y*(row+8)))
	}

	// Start the file.
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer file.Close()
	out := bufio.NewWriterSize(file, 1<<20)
	_, _ = out.Write(header)

	// Write the rows, each channel whole before the next.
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

	// The writer keeps the first error of any row for its flush.
	if err := out.Flush(); err != nil {
		return err
	}
	return file.Close()
}
