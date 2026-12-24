// Package kv3 reads binary KeyValues3 versions 4 and 5 and writes version 5,
// the format Source 2 compiled resources store their data in.
//
// Decode accepts untrusted input: malformed data returns an error and
// never panics, and a Limit bounds the memory and work it can demand.
package kv3

import (
	"encoding/binary"
	"strconv"

	"github.com/pkg/errors"
)

// errTruncated reports a buffer whose values run past its lanes.
var errTruncated = errors.New("KeyValues3 data is truncated")

// Blob is a binary blob: its bytes, or only its size when the payload
// could not be read.
type Blob struct {
	// Size is the blob's length in bytes.
	Size int
	// Data is the blob's bytes, nil when the payload was unreadable.
	Data []byte
}

// MarshalJSON writes a blob as its size, so a dump of a resource stays
// readable.
func (b Blob) MarshalJSON() ([]byte, error) {
	return []byte(strconv.Itoa(b.Size)), nil
}

// Decode reads binary KeyValues3 data, taking up to DefaultLimit of memory.
// Data from someone the caller does not trust needs a smaller Limit of its own.
func Decode(data []byte) (any, error) {
	limit := DefaultLimit
	return limit.Decode(data)
}

// Decode reads binary KeyValues3 data, or returns ErrLimit when it needs more
// memory than l has left. Objects decode as map[string]any and arrays as
// []any; the scalars as nil, bool, int64, uint64, float64, string and Blob.
// Flags are dropped. Blobs and data stored uncompressed alias data.
func (l *Limit) Decode(data []byte) (any, error) {
	switch {
	case len(data) >= 4 && binary.LittleEndian.Uint32(data) == magic4:
		return l.decode4(data)
	case len(data) < headerSize:
		return nil, errTruncated
	case binary.LittleEndian.Uint32(data) != magic:
		return nil, errors.New("Expected binary KeyValues3 version 4 or 5")
	default:
		return l.decode5(data)
	}
}

// packing is what the header of either version says about how the data after
// it is packed.
type packing struct {
	// compression is the method, one of the constants above.
	compression int
	// frame is the most bytes an LZ4 block of the blobs' payload unpacks to.
	frame int
	// blobs counts the blobs, and blobSize is their bytes in all.
	blobs, blobSize int
}

// readPacking reads the fields both versions keep in the same place.
func readPacking(header []byte) packing {
	return packing{
		compression: field(header, 20),
		frame:       int(binary.LittleEndian.Uint16(header[26:])),
		blobs:       field(header, 56),
		blobSize:    field(header, 60),
	}
}

// field reads the header's signed 4-byte field at offset at.
func field(header []byte, at int) int {
	return int(int32(binary.LittleEndian.Uint32(header[at:])))
}

// stored is one buffer's length and its length in the file.
type stored struct {
	size, packed int
}

// header5 is a version 5 header.
type header5 struct {
	packing
	// first and second are the two buffers.
	first, second stored
	// auxiliary and main count the values in each lane of the first and the
	// second buffer.
	auxiliary, main [4]int
	// objects counts the object sizes, and types the type bytes.
	objects, types int
}

// readHeader5 reads a version 5 header. A buffer stored uncompressed takes its
// own length in the file.
func readHeader5(data []byte) header5 {
	h := header5{
		packing:   readPacking(data),
		first:     stored{size: field(data, 72), packed: field(data, 76)},
		second:    stored{size: field(data, 80), packed: field(data, 84)},
		auxiliary: [4]int{field(data, 28), field(data, 64), field(data, 32), field(data, 36)},
		main:      [4]int{field(data, 88), field(data, 92), field(data, 96), field(data, 100)},
		objects:   field(data, 108),
		types:     field(data, 40),
	}
	if h.compression == compressionNone {
		h.first.packed, h.second.packed = h.first.size, h.second.size
	}
	return h
}

// decode5 reads binary KeyValues3 version 5. Its first buffer holds the
// strings and the auxiliary lanes, and its second the object sizes, the main
// lanes, the types and the blob sizes.
func (l *Limit) decode5(data []byte) (any, error) {
	// Unpack both buffers, which follow the header.
	h := readHeader5(data)
	secondAt := headerSize + h.first.packed
	payloadAt := secondAt + h.second.packed
	if h.first.packed < 0 || h.second.packed < 0 || payloadAt > len(data) {
		return nil, errTruncated
	}
	first, err := l.unpack(h.compression, data[headerSize:secondAt], h.first.size)
	if err != nil {
		return nil, err
	}
	second, err := l.unpack(h.compression, data[secondAt:payloadAt], h.second.size)
	if err != nil {
		return nil, err
	}

	// The first buffer's 1-byte lane starts with the strings, and its 4-byte
	// lane with their count.
	d := &decoder{limit: l}
	auxiliary, _, ok := splitLanes(first, 0, h.auxiliary)
	if !ok {
		return nil, errTruncated
	}
	d.current = &auxiliary
	d.readStrings(int(int32(d.u32())))
	if d.err != nil {
		return nil, d.err
	}

	// The second starts with the object sizes and the main lanes.
	if h.objects < 0 || h.objects*4 > len(second) {
		return nil, errTruncated
	}
	d.objects = second[:h.objects*4]
	main, typesAt, ok := splitLanes(second, h.objects*4, h.main)
	if !ok {
		return nil, errTruncated
	}
	chunks, err := d.readTail(second, typesAt, typesAt+h.types, h.blobs)
	if err != nil {
		return nil, err
	}

	// The blobs' bytes follow both buffers.
	if h.blobs > 0 {
		if d.payload, err = l.blobPayload(h.packing, data[payloadAt:], chunks); err != nil {
			return nil, err
		}
	}
	return d.root(&main, &auxiliary)
}

// decode4 reads binary KeyValues3 version 4, which older resources in the
// game still use. Its one buffer holds the lanes, then the strings and the
// types, whose length together the header names, then the blob sizes and the
// end marker; an object's size is the next value of its 4-byte lane.
func (l *Limit) decode4(data []byte) (any, error) {
	// Read the lane counts and the buffer's sizes.
	if len(data) < header4Size {
		return nil, errTruncated
	}
	h := readPacking(data)
	counts := [4]int{field(data, 28), field(data, 64), field(data, 32), field(data, 36)}
	tail := field(data, 40)
	size, packed := field(data, 48), field(data, 52)
	if h.compression == compressionNone {
		packed = size
	}
	payloadAt := header4Size + packed
	if size < 0 || packed < 0 || payloadAt > len(data) {
		return nil, errTruncated
	}

	// Unpack the buffer. A Zstandard frame holds the blobs' bytes right after
	// it.
	whole := size
	if h.compression == compressionZstd && h.blobSize > 0 {
		whole += h.blobSize
	}
	buffer, err := l.unpack(h.compression, data[header4Size:payloadAt], whole)
	if err != nil {
		return nil, err
	}
	buffer, payload := buffer[:size], buffer[size:]

	// The 4-byte lane starts with the string count, and the strings follow
	// the lanes at an 8-byte boundary, even when the 8-byte lane is empty.
	d := &decoder{limit: l, inlineObjects: true, payload: payload}
	main, stringsAt, ok := splitLanes(buffer, 0, counts)
	stringsAt = (stringsAt + 7) / 8 * 8
	if !ok || stringsAt > len(buffer) {
		return nil, errTruncated
	}

	// Read the strings, which leave the types behind them.
	d.current = &main
	stringCount := int(int32(d.u32()))
	rest := lanes{buffer[stringsAt:]}
	d.current = &rest
	d.readStrings(stringCount)
	if d.err != nil {
		return nil, d.err
	}

	// The types fill the rest of the tail.
	chunks, err := d.readTail(buffer, len(buffer)-len(rest[0]), stringsAt+tail, h.blobs)
	if err != nil {
		return nil, err
	}

	// With any other compression the blobs' bytes follow the buffer, as in
	// version 5. There are no auxiliary lanes.
	if h.blobs > 0 && h.compression != compressionZstd {
		if d.payload, err = l.blobPayload(h, data[payloadAt:], chunks); err != nil {
			return nil, err
		}
	}
	return d.root(&main, &main)
}
