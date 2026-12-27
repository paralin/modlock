package kv3

import (
	"encoding/binary"
	"math"
	"reflect"
	"testing"
)

// TestEncode encodes every kind of value, decodes it back, and refuses every
// truncation of the encoding.
func TestEncode(t *testing.T) {
	// Encode one value of each kind, nested.
	value := Object{
		{Key: "name", Value: "panel"},
		{Key: "material", Value: Resource("materials/a.vmat")},
		{Key: "empty", Value: ""},
		{Key: "nothing", Value: nil},
		{Key: "on", Value: true},
		{Key: "off", Value: false},
		{Key: "small", Value: -7},
		{Key: "unsigned", Value: uint32(math.MaxUint32)},
		{Key: "large", Value: int64(math.MinInt64)},
		{Key: "huge", Value: uint64(math.MaxUint64)},
		{Key: "half", Value: 0.5},
		{Key: "list", Value: []any{"panel", 1, []any{}, map[string]any{"b": 2, "a": "x"}}},
	}
	data, err := Encode(value)
	if err != nil {
		t.Fatal(err)
	}

	// Decode it back to the decoder's types.
	decoded, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"name": "panel", "material": "materials/a.vmat", "empty": "", "nothing": nil, "on": true, "off": false,
		"small": int64(-7), "unsigned": int64(math.MaxUint32), "large": int64(math.MinInt64),
		"huge": uint64(math.MaxUint64), "half": 0.5,
		"list": []any{"panel", int64(1), []any{}, map[string]any{"a": "x", "b": int64(2)}},
	}
	if !reflect.DeepEqual(decoded, want) {
		t.Fatalf("decoded %#v", decoded)
	}

	// A cut encoding fails instead of panicking.
	for size := range len(data) {
		if _, err := Decode(data[:size]); err == nil {
			t.Fatalf("Decode accepted the encoding cut to %d bytes", size)
		}
	}
}

// TestEncodeBlob checks that an empty blob round-trips with the second end
// marker, without which the engine rejects the data, and that a blob with bytes
// is an error.
func TestEncodeBlob(t *testing.T) {
	data, err := Encode([]any{Blob{}, "after"})
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	if want := []any{Blob{Data: []byte{}}, "after"}; !reflect.DeepEqual(decoded, want) {
		t.Fatalf("decoded %#v", decoded)
	}

	// The marker follows the two buffers.
	h := readHeader5(data)
	tail := data[headerSize+h.first.packed+h.second.packed:]
	if len(tail) != 4 || binary.LittleEndian.Uint32(tail) != end {
		t.Fatalf("the data ends with %x", tail)
	}

	// A blob holds bytes when either its size or its data says so.
	for _, blob := range []Blob{{Size: 1, Data: []byte{1}}, {Size: 1}, {Data: []byte{1}}} {
		if _, err := Encode(blob); err == nil {
			t.Fatalf("Encode accepted %#v", blob)
		}
	}
}
