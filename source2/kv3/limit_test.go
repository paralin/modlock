package kv3

import (
	"bytes"
	"encoding/binary"
	"runtime"
	"slices"
	"testing"

	"github.com/klauspost/compress/zstd"
	"github.com/pkg/errors"
)

// TestLimit decodes small data that claims or holds far more than its own
// size, and checks that each is refused before its memory is taken.
func TestLimit(t *testing.T) {
	// Keep each limit small against what the data would take.
	const (
		limit   = 1 << 20
		most    = 8 << 20
		claimed = 1 << 24
	)
	word := func(values ...uint32) []byte {
		var out []byte
		for _, value := range values {
			out = binary.LittleEndian.AppendUint32(out, value)
		}
		return out
	}
	compressed := zstdFrame(t, make([]byte, claimed))
	empty := append(word(0), word(end)...)

	for name, test := range map[string]struct {
		buffers  buffers
		overruns bool
	}{
		// A string of one byte takes a header of sixteen.
		"empty strings": {buffers: buffers{
			compression: compressionZstd, counts1: [4]int{claimed - 8, 0, 1},
			first:  zstdFrame(t, append(make([]byte, claimed-8), word(claimed-8)...)),
			size1:  claimed - 4,
			second: zstdFrame(t, empty), size2: len(empty),
		}},

		// Each object claims every member before it holds one.
		"nested objects": {buffers: buffers{
			counts1: [4]int{0, 0, 1}, first: word(0),
			objects: 3, counts2: [4]int{0, 0, 3}, types: 3,
			second: slices.Concat(word(1<<22, 1<<22, 1<<22, 0, 0, 0), []byte{9, 9, 9}, word(end)),
		}},

		// An array of nulls takes no bytes for its items.
		"typed array": {buffers: buffers{
			counts1: [4]int{0, 0, 1}, first: word(0),
			counts2: [4]int{0, 0, 1}, types: 2,
			second: slices.Concat(word(claimed), []byte{10, 1}, word(end)),
		}},

		// The blobs' payload unpacks apart from both buffers.
		"blob payload": {buffers: buffers{
			compression: compressionZstd, counts1: [4]int{0, 0, 1},
			first: zstdFrame(t, word(0)), size1: 4,
			types: 1, blobs: 1, blobSize: claimed,
			second: zstdFrame(t, slices.Concat([]byte{7}, word(claimed, end))), size2: 9,
			payload: compressed,
		}},

		// A frame may hold more than the size the header declares.
		"understated size": {overruns: true, buffers: buffers{
			compression: compressionZstd,
			first:       compressed, size1: 4,
			second: zstdFrame(t, empty), size2: len(empty),
		}},
	} {
		t.Run(name, func(t *testing.T) {
			// Decode the data, counting what it allocates.
			data := test.buffers.encode()
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			left := Limit(limit)
			_, err := left.Decode(data)
			runtime.ReadMemStats(&after)

			// Require the refusal, and that little was taken before it.
			if err == nil || !test.overruns && !errors.Is(err, ErrLimit) {
				t.Errorf("Decode returned %v", err)
			}
			if took := after.TotalAlloc - before.TotalAlloc; took > most {
				t.Errorf("%d bytes of data took %d bytes of memory", len(data), took)
			}
		})
	}
}

// TestLimitCharges checks that decoding charges at least the memory it takes,
// and that one limit runs out over several pieces of data.
func TestLimitCharges(t *testing.T) {
	// Encode records of each kind of value, some objects just past a size at
	// which Go's maps double.
	wide := map[string]any{}
	for i := range 450 {
		wide[string(rune('a'+i%26))+string(rune('0'+i/26))] = i
	}
	var records []any
	for i := range 2000 {
		records = append(records, map[string]any{"name": "a", "list": []any{i, 0.5, "b"}, "inner": map[string]any{}})
	}
	data, err := Encode([]any{records, wide, wide, wide})
	if err != nil {
		t.Fatal(err)
	}

	// Compare the charge with the memory.
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	left := DefaultLimit
	_, err = left.Decode(data)
	runtime.ReadMemStats(&after)
	charged, took := int64(DefaultLimit-left), int64(after.TotalAlloc-before.TotalAlloc)
	if err != nil || took > charged || charged > 3*took {
		t.Errorf("Decode charged %d for %d bytes: %v", charged, took, err)
	}

	// A limit with room for the data once refuses it a second time.
	left = Limit(charged)
	if _, err := left.Decode(data); err != nil {
		t.Error(err)
	}
	if _, err := left.Decode(data); !errors.Is(err, ErrLimit) {
		t.Errorf("a spent limit returned %v", err)
	}
}

// buffers are the parts of version 5 data a test sets by hand.
type buffers struct {
	// compression names how first, second and payload are stored.
	compression int
	// counts1 and counts2 are each buffer's lane counts, by width.
	counts1, counts2 [4]int
	// first, second and payload are the stored bytes.
	first, second, payload []byte
	// size1 and size2 are the unpacked sizes the header declares.
	size1, size2 int
	// types, objects and blobs count the second buffer's tables, and
	// blobSize is the payload's unpacked size.
	types, objects, blobs, blobSize int
}

// encode writes the header and the stored bytes after it.
func (b buffers) encode() []byte {
	// Data stored as it is declares its own length.
	if b.compression == compressionNone {
		b.size1, b.size2 = len(b.first), len(b.second)
	}

	// Place each field the decoder reads.
	header := make([]byte, headerSize)
	for at, value := range map[int]int{
		0: magic, 20: b.compression,
		28: b.counts1[0], 64: b.counts1[1], 32: b.counts1[2], 36: b.counts1[3],
		40: b.types, 56: b.blobs, 60: b.blobSize,
		72: b.size1, 76: len(b.first), 80: b.size2, 84: len(b.second),
		88: b.counts2[0], 92: b.counts2[1], 96: b.counts2[2], 100: b.counts2[3],
		108: b.objects,
	} {
		binary.LittleEndian.PutUint32(header[at:], uint32(value))
	}
	return slices.Concat(header, b.first, b.second, b.payload)
}

// zstdFrame compresses data as one frame.
func zstdFrame(t *testing.T, data []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	encoder, err := zstd.NewWriter(&out)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := encoder.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := encoder.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}
