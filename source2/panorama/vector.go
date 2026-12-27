package panorama

import (
	"encoding/binary"
	"hash/crc32"
)

// vectorHeader is the size of what a compiled vector image's DATA block holds
// ahead of its body: the body's CRC-32, little endian, and two zero bytes.
// The game draws nothing from a block without it.
const vectorHeader = 6

// vectorData returns the DATA block of a compiled vector image with body.
func vectorData(body []byte) []byte {
	// The two bytes after the checksum stay zero.
	data := make([]byte, vectorHeader, vectorHeader+len(body))
	binary.LittleEndian.PutUint32(data, crc32.ChecksumIEEE(body))
	return append(data, body...)
}

// VectorSource returns the image a compiled .vsvg_c's DATA block holds,
// which is its SVG text. A block without the header, as earlier versions of
// Compile wrote it, is returned whole.
func VectorSource(data []byte) []byte {
	// SVG text does not carry zero bytes, so only a header matches all three.
	if len(data) < vectorHeader || data[4] != 0 || data[5] != 0 ||
		binary.LittleEndian.Uint32(data) != crc32.ChecksumIEEE(data[vectorHeader:]) {
		return data
	}
	return data[vectorHeader:]
}
