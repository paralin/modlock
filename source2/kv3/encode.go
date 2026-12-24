package kv3

import (
	"bytes"
	"encoding/binary"
	"maps"
	"math"
	"reflect"
	"slices"

	"github.com/pkg/errors"
)

// Object is a KeyValues3 object whose members keep their order. Encode also
// takes a map[string]any, whose members it writes in key order.
type Object []Member

// Member is one key and value of an Object.
type Member struct {
	// Key names the member.
	Key string
	// Value is the member's value.
	Value any
}

// genericFormat is the generic KeyValues3 format's GUID,
// 7412167c-06e9-4698-aff2-e63eb59037e7, as the header stores it.
const genericFormat = "\x7c\x16\x12\x74\xe9\x06\x98\x46\xaf\xf2\xe6\x3e\xb5\x90\x37\xe7"

// frameSize is the LZ4 frame size the header names.
const frameSize = 16384

// Encode writes value as binary KeyValues3 version 5 with LZ4 compression,
// the form the resource compiler writes. It takes nil, bool, every integer
// type, float32, float64, string, []any, Object and map[string]any. An
// integer is written in the narrowest of int32, uint32, int64 and uint64 that
// holds it.
func Encode(value any) ([]byte, error) {
	// Walk the value into the typed lanes.
	e := &encoder{ids: make(map[string]uint32)}
	if err := e.walk(value, 0); err != nil {
		return nil, err
	}

	// The first buffer holds the strings, then their count.
	first := binary.LittleEndian.AppendUint32(pad(e.strings, 4), uint32(len(e.ids)))
	packedFirst := lz4Literals(first)

	// The second holds the object sizes, then each lane at its alignment,
	// then the types and the end marker.
	second := slices.Concat(e.lengths, e.bytes4)
	if len(e.bytes8) != 0 {
		second = append(pad(second, 8), e.bytes8...)
	}
	second = binary.LittleEndian.AppendUint32(append(second, e.types...), endMarker)
	packedSecond := lz4Literals(second)

	// The header names the format, then the compression with its frame size,
	// then the sizes and counts in the order version 5 declares them: no
	// blobs, no one- or two-byte values, and one block per buffer.
	objects, arrays := len(e.lengths)/4, e.arrays
	out := binary.LittleEndian.AppendUint32(nil, magic5)
	out = append(out, genericFormat...)
	for _, field := range []int{
		compressionLZ4, frameSize << 16,
		len(e.strings), 1, 0, len(e.types), objects&0xffff | arrays<<16,
		len(first) + len(second), len(packedFirst) + len(packedSecond),
		0, 0, 0, 0,
		len(first), len(packedFirst), len(second), len(packedSecond),
		0, 0, len(e.bytes4) / 4, len(e.bytes8) / 8,
		0, objects, arrays, 0,
	} {
		out = binary.LittleEndian.AppendUint32(out, uint32(field))
	}
	return slices.Concat(out, packedFirst, packedSecond), nil
}

// encoder accumulates the lanes of one value walk.
type encoder struct {
	// ids numbers each distinct string by its first use.
	ids map[string]uint32
	// strings holds the null-terminated strings by number.
	strings []byte
	// types is the type of each value in walk order.
	types []byte
	// lengths is the member count of each object.
	lengths []byte
	// bytes4 holds the four-byte values.
	bytes4 []byte
	// bytes8 holds the eight-byte values.
	bytes8 []byte
	// arrays counts the arrays.
	arrays int
}

// walk appends value and everything it holds.
func (e *encoder) walk(value any, depth int) error {
	// Append a container before what it holds.
	if depth > maxDepth {
		return errors.New("KeyValues3 value nests too deeply")
	}
	switch v := value.(type) {
	case nil:
		e.kind(kindNull)
		return nil
	case bool:
		if v {
			e.kind(kindTrue)
		} else {
			e.kind(kindFalse)
		}
		return nil
	case string:
		e.put4(kindString, e.text(v))
		return nil
	case []any:
		e.arrays++
		e.put4(kindArray, uint32(len(v)))
		for _, item := range v {
			if err := e.walk(item, depth+1); err != nil {
				return err
			}
		}
		return nil
	case map[string]any:
		object := make(Object, 0, len(v))
		for _, key := range slices.Sorted(maps.Keys(v)) {
			object = append(object, Member{Key: key, Value: v[key]})
		}
		return e.walk(object, depth)
	case Object:
		e.kind(kindObject)
		e.lengths = binary.LittleEndian.AppendUint32(e.lengths, uint32(len(v)))
		for _, member := range v {
			e.bytes4 = binary.LittleEndian.AppendUint32(e.bytes4, e.text(member.Key))
			if err := e.walk(member.Value, depth+1); err != nil {
				return err
			}
		}
		return nil
	}

	// Append a number of any width.
	number := reflect.ValueOf(value)
	switch {
	case number.CanInt():
		e.integer(number.Int())
	case number.CanUint() && number.Uint() > math.MaxInt64:
		e.put8(kindUint64, number.Uint())
	case number.CanUint():
		e.integer(int64(number.Uint()))
	case number.CanFloat():
		e.put8(kindDouble, math.Float64bits(number.Float()))
	default:
		return errors.Errorf("KeyValues3 cannot hold a %T", value)
	}
	return nil
}

// kind appends the type of a value.
func (e *encoder) kind(k kind) { e.types = append(e.types, byte(k)) }

// put4 appends a value of the kind k to the four-byte lane.
func (e *encoder) put4(k kind, v uint32) {
	e.kind(k)
	e.bytes4 = binary.LittleEndian.AppendUint32(e.bytes4, v)
}

// put8 appends a value of the kind k to the eight-byte lane.
func (e *encoder) put8(k kind, v uint64) {
	e.kind(k)
	e.bytes8 = binary.LittleEndian.AppendUint64(e.bytes8, v)
}

// integer appends an integer as int32, uint32 or int64.
func (e *encoder) integer(v int64) {
	switch {
	case v == int64(int32(v)):
		e.put4(kindInt32, uint32(v))
	case v == int64(uint32(v)):
		e.put4(kindUint32, uint32(v))
	default:
		e.put8(kindInt64, uint64(v))
	}
}

// text returns the id of a string, numbering it on first use; the empty
// string is -1.
func (e *encoder) text(s string) uint32 {
	if s == "" {
		return math.MaxUint32
	}
	id, ok := e.ids[s]
	if !ok {
		id = uint32(len(e.ids))
		e.ids[s] = id
		e.strings = append(append(e.strings, s...), 0)
	}
	return id
}

// lz4Literals encodes data as one LZ4 block of literals. Every LZ4 decoder
// reads it, and the small resources this package writes gain little from
// matches.
func lz4Literals(data []byte) []byte {
	// The token holds the literal length up to 15; longer lengths continue in
	// bytes of 255 and a remainder.
	out := []byte{byte(min(len(data), 15) << 4)}
	if rest := len(data) - 15; rest >= 0 {
		out = append(out, bytes.Repeat([]byte{255}, rest/255)...)
		out = append(out, byte(rest%255))
	}
	return append(out, data...)
}

// pad appends zeros to b up to a multiple of alignment, a power of two.
func pad(b []byte, alignment int) []byte {
	return append(b, make([]byte, -len(b)&(alignment-1))...)
}
