// Package kv3 reads binary KeyValues3 versions 4 and 5 and writes version 5,
// the format Source 2 compiled resources store their data in.
//
// Decode accepts untrusted input: malformed data returns an error and
// never panics, and a value budget bounds the work one buffer can demand.
package kv3

import (
	"bytes"
	"encoding/binary"

	"github.com/klauspost/compress/zstd"
	"github.com/pierrec/lz4/v4"
	"github.com/pkg/errors"
)

const (
	// magic4 opens version 4 data, "\x043VK" in file order.
	magic4 = 0x4b563304
	// magic5 opens version 5 data, "\x053VK".
	magic5 = 0x4b563305
	// headerSize4 is the length of the version 4 header.
	headerSize4 = 72
	// headerSize5 is the length of the version 5 header.
	headerSize5 = 120
	// endMarker follows the types and the blob sizes of a buffer.
	endMarker = 0xffeedd00
)

const (
	// maxUnpacked bounds how large a buffer or a payload may unpack.
	maxUnpacked = 1 << 30
	// maxWindow bounds the Zstandard window a buffer may ask for beyond its
	// own size.
	maxWindow = 1 << 27
	// lz4Window is how far back an LZ4 block may refer.
	lz4Window = 64 << 10
	// maxDepth bounds how deeply values may nest.
	maxDepth = 256
	// maxFreeValues bounds how many values that cost no bytes, such as a typed
	// array of empty values, one buffer may hold, so a short input cannot claim
	// unbounded work. Every other value reads at least one byte, so a buffer
	// may hold one more for each; a map's physics holds tens of millions.
	maxFreeValues = 1 << 22
)

// The compression methods a header names.
const (
	// compressionNone stores each buffer as it is.
	compressionNone = 0
	// compressionLZ4 stores each buffer as one LZ4 block.
	compressionLZ4 = 1
	// compressionZstd stores each buffer as one Zstandard frame.
	compressionZstd = 2
)

// errTruncated reports a buffer whose values run past its lanes.
var errTruncated = errors.New("KeyValues3 data is truncated")

// Decode reads binary KeyValues3 data. Objects decode as map[string]any and
// arrays as []any; the scalars as nil, bool, int64, uint64, float64, string
// and Blob. Flags are dropped.
func Decode(data []byte) (any, error) {
	// Unpack the buffers of the version the magic names.
	if len(data) < 4 {
		return nil, errTruncated
	}
	var d *decoder
	var err error
	switch binary.LittleEndian.Uint32(data) {
	case magic4:
		d, err = open4(data)
	case magic5:
		d, err = open5(data)
	default:
		err = errors.New("Expected binary KeyValues3 version 4 or 5")
	}
	if err != nil {
		return nil, err
	}

	// Read the root value.
	value := d.value(d.kind(), &d.main, 0)
	if d.err != nil {
		return nil, d.err
	}
	return value, nil
}

// header is data that opens with a version 4 or 5 header, whose fields the
// two versions keep at the same offsets up to the first version-specific one.
type header []byte

// field reads the 32-bit field at an offset.
func (h header) field(at int) int { return int(int32(binary.LittleEndian.Uint32(h[at:]))) }

// compression returns the compression method.
func (h header) compression() int { return h.field(20) }

// counts returns how many 1-, 2-, 4- and 8-byte values the lanes of the
// version 4 buffer, or the first of version 5, hold.
func (h header) counts() [4]int { return [4]int{h.field(28), h.field(64), h.field(32), h.field(36)} }

// blobs returns how many blobs the data holds.
func (h header) blobs() int { return h.field(56) }

// blobSize returns the length of every blob's bytes together.
func (h header) blobSize() int { return h.field(60) }

// open5 unpacks version 5 data, whose first buffer holds the strings and the
// lanes of auxiliary arrays, and whose second holds everything else.
func open5(data header) (*decoder, error) {
	// Find both buffers, which follow the header.
	if len(data) < headerSize5 {
		return nil, errTruncated
	}
	size1, packed1, size2, packed2 := data.field(72), data.field(76), data.field(80), data.field(84)
	if data.compression() == compressionNone {
		packed1, packed2 = size1, size2
	}
	body := data[headerSize5:]
	if packed1 < 0 || packed2 < 0 || packed1+packed2 > len(body) {
		return nil, errTruncated
	}

	// Unpack them.
	first, err := unpack(data.compression(), body[:packed1], size1)
	if err != nil {
		return nil, err
	}
	second, err := unpack(data.compression(), body[packed1:packed1+packed2], size2)
	if err != nil {
		return nil, err
	}

	// The first buffer's 1-byte lane starts with the strings and its 4-byte
	// lane with their count.
	d := &decoder{budget: maxFreeValues + len(first) + len(second)}
	if _, err := d.auxiliary.split(first, 0, data.counts()); err != nil {
		return nil, err
	}
	if err := d.readStrings(int(int32(d.next(&d.auxiliary, 2))), &d.auxiliary[0]); err != nil {
		return nil, err
	}

	// The second buffer starts with the object sizes, then the main lanes and
	// the types.
	objects := data.field(108) * 4
	if objects < 0 || objects > len(second) {
		return nil, errTruncated
	}
	d.objects = second[:objects]
	counts := [4]int{data.field(88), data.field(92), data.field(96), data.field(100)}
	typesAt, err := d.main.split(second, objects, counts)
	if err != nil {
		return nil, err
	}
	chunks, err := d.readTypes(second, typesAt, typesAt+data.field(40), data.blobs())
	if err != nil {
		return nil, err
	}

	// The blobs' bytes follow both buffers.
	if data.blobs() > 0 {
		d.payload = blobPayload(data, body[packed1+packed2:], chunks)
	}
	return d, nil
}

// open4 unpacks version 4 data, which older resources in the game still use.
// Its one buffer holds the lanes, then the strings and the types, whose length
// together the header names; an object's size is the next value of its 4-byte
// lane, and there are no auxiliary lanes.
func open4(data header) (*decoder, error) {
	// Find the buffer, which follows the header.
	if len(data) < headerSize4 {
		return nil, errTruncated
	}
	compression, size, packed := data.compression(), data.field(48), data.field(52)
	if compression == compressionNone {
		packed = size
	}
	body := data[headerSize4:]
	if size < 0 || packed < 0 || packed > len(body) {
		return nil, errTruncated
	}

	// Unpack it. A Zstandard frame holds the blobs' bytes after it.
	whole := size
	if compression == compressionZstd {
		whole += max(0, data.blobSize())
	}
	buffer, err := unpack(compression, body[:packed], whole)
	if err != nil {
		return nil, err
	}
	d := &decoder{budget: maxFreeValues + len(buffer), inlineObjects: true}
	buffer, d.payload = buffer[:size], buffer[size:]

	// The 4-byte lane starts with the string count, and the strings follow
	// the lanes at an 8-byte boundary, even when the 8-byte lane is empty.
	lanesEnd, err := d.main.split(buffer, 0, data.counts())
	stringsAt := (lanesEnd + 7) &^ 7
	if err != nil || stringsAt > len(buffer) {
		return nil, errTruncated
	}
	rest := buffer[stringsAt:]
	if err := d.readStrings(int(int32(d.next(&d.main, 2))), &rest); err != nil {
		return nil, err
	}

	// The types fill the rest of the length the strings share with them.
	chunks, err := d.readTypes(buffer, len(buffer)-len(rest), stringsAt+data.field(40), data.blobs())
	if err != nil {
		return nil, err
	}

	// Without Zstandard the blobs' bytes follow the buffer, as in version 5.
	if data.blobs() > 0 && compression != compressionZstd {
		d.payload = blobPayload(data, body[packed:], chunks)
	}
	return d, nil
}

// blobPayload unpacks every blob's bytes from packed, which ends with an end
// marker: stored as they are, as one Zstandard frame, or as LZ4 blocks of at
// most the header's frame size each, whose packed sizes are the 2-byte entries
// of chunks. It returns nil when the payload cannot be read, so the blobs keep
// only their sizes.
func blobPayload(data header, packed, chunks []byte) []byte {
	// Stored and Zstandard payloads unpack like a buffer.
	size := data.blobSize()
	packed = bytes.TrimSuffix(packed, binary.LittleEndian.AppendUint32(nil, endMarker))
	if data.compression() != compressionLZ4 {
		out, err := unpack(data.compression(), packed, size)
		if err != nil || len(out) < size {
			return nil
		}
		return out[:size]
	}

	// LZ4 blocks follow one another, and each may refer back into the bytes
	// before it.
	if size < 0 || size > maxUnpacked {
		return nil
	}
	frame := int(binary.LittleEndian.Uint16(data[26:]))
	if frame == 0 {
		frame = size
	}
	out := make([]byte, 0, size)
	for ; len(chunks) >= 2; chunks = chunks[2:] {
		n := int(binary.LittleEndian.Uint16(chunks))
		if n > len(packed) {
			return nil
		}
		got, err := lz4.UncompressBlockWithDict(packed[:n], out[len(out):min(size, len(out)+frame)], out[max(0, len(out)-lz4Window):])
		if err != nil {
			return nil
		}
		out, packed = out[:len(out)+got], packed[n:]
	}
	if len(out) != size {
		return nil
	}
	return out
}

// unpack decompresses one buffer into size bytes. An uncompressed buffer is
// its own bytes.
func unpack(compression int, packed []byte, size int) ([]byte, error) {
	// Bound the size before allocating it.
	if size < 0 || size > maxUnpacked {
		return nil, errTruncated
	}

	// Decompress it whole.
	var out []byte
	var err error
	switch compression {
	case compressionNone:
		return packed, nil
	case compressionLZ4:
		var n int
		out = make([]byte, size)
		n, err = lz4.UncompressBlock(packed, out)
		out = out[:max(0, n)]
	case compressionZstd:
		// The window may be larger than a small buffer, so the limit leaves
		// room for it; the length check below still bounds the output.
		var z *zstd.Decoder
		if z, err = zstd.NewReader(nil, zstd.WithDecoderMaxMemory(uint64(size)+maxWindow)); err == nil {
			defer z.Close()
			out, err = z.DecodeAll(packed, make([]byte, 0, size))
		}
	default:
		return nil, errors.Errorf("Unknown KeyValues3 compression %d", compression)
	}

	// Refuse any other length than the header names.
	if err != nil {
		return nil, errors.Wrap(err, "Decompress KeyValues3 data")
	}
	if len(out) != size {
		return nil, errTruncated
	}
	return out, nil
}
