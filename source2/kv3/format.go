package kv3

const (
	// magic is the binary KeyValues3 version 5 header magic, "\x053VK" in file
	// order.
	magic = 0x4b563305
	// magic4 is the version 4 header magic, "\x043VK".
	magic4 = 0x4b563304
	// headerSize is the length of the version 5 header that precedes the
	// buffers.
	headerSize = 120
	// header4Size is the length of the version 4 header.
	header4Size = 72
	// end is the marker that follows the types of a KeyValues3 buffer.
	end = 0xffeedd00
	// maxDepth bounds how deeply values may nest.
	maxDepth = 256
)

// Compression methods named by the header.
const (
	// compressionNone stores both buffers as they are.
	compressionNone = 0
	// compressionLZ4 stores each buffer as one LZ4 block.
	compressionLZ4 = 1
	// compressionZstd stores each buffer as one Zstandard frame.
	compressionZstd = 2
)

// The type of a value, one byte for each in the types of a buffer. A type that
// names its value, such as kindTrue, stores nothing in the lanes.
const (
	kindNull   = 1
	kindBool   = 2
	kindInt64  = 3
	kindUint64 = 4
	kindDouble = 5
	kindString = 6
	kindBlob   = 7
	// kindArray is an array whose items each have a type of their own.
	kindArray  = 8
	kindObject = 9
	// kindTypedArray is an array whose items share the type that follows.
	kindTypedArray = 10
	kindInt32      = 11
	kindUint32     = 12
	kindTrue       = 13
	kindFalse      = 14
	kindInt64Zero  = 15
	kindInt64One   = 16
	kindDoubleZero = 17
	kindDoubleOne  = 18
	kindFloat      = 19
	kindInt16      = 20
	kindUint16     = 21
	kindInt8       = 22
	kindUint8      = 23
	// kindShortArray is a typed array whose length fits one byte.
	kindShortArray = 24
	// kindAuxiliaryArray is a short array whose items read their scalars from
	// the auxiliary lanes.
	kindAuxiliaryArray = 25
	// kindZero and kindOne are integers, as kindInt64Zero and kindInt64One are.
	kindZero = 26
	kindOne  = 27
)

// A type byte's low bits are the type; each bit above them adds a byte that
// this package skips.
const (
	kindMask     = 0x3f
	kindReserved = 0x40
	kindFlagged  = 0x80
)

// flagResource is the flag byte of a string that names a resource.
const flagResource = 1

// lanes are a buffer's 1-, 2-, 4- and 8-byte values, each kept together.
type lanes [4][]byte

// splitLanes splits a buffer's lanes from offset, each aligned to its width
// when it holds values, and returns them with their end.
func splitLanes(buffer []byte, offset int, counts [4]int) (lanes, int, bool) {
	var out lanes
	for index, count := range counts {
		width := 1 << index
		if count < 0 || count > len(buffer) {
			return out, 0, false
		}
		if count > 0 {
			offset = (offset + width - 1) / width * width
		}
		if offset+count*width > len(buffer) {
			return out, 0, false
		}
		out[index] = buffer[offset : offset+count*width]
		offset += count * width
	}
	return out, offset, true
}
