package kv3

import (
	"encoding/binary"
	"maps"
	"math"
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

// Resource is the path of another compiled resource, such as a material's
// "materials/a.vmat". Encode marks it as the resource compiler does, and
// Decode returns it as a string.
type Resource string

// The generic KeyValues3 format GUID 7412167c-06e9-4698-aff2-e63eb59037e7,
// in the byte order the header stores it.
var genericFormat = [16]byte{
	0x7c, 0x16, 0x12, 0x74, 0xe9, 0x06, 0x98, 0x46,
	0xaf, 0xf2, 0xe6, 0x3e, 0xb5, 0x90, 0x37, 0xe7,
}

// frameSize is the LZ4 frame size the header names.
const frameSize = 16384

// Encode writes value as binary KeyValues3 version 5 with LZ4 compression,
// the form the resource compiler writes. It takes nil, bool, every integer
// type, float32, float64, string, Resource, []any, Object, map[string]any and
// an empty Blob, which each entity of a compiled map holds.
// An integer is written in the narrowest of int32, uint32, int64 and uint64
// that holds it.
func Encode(value any) ([]byte, error) {
	// Walk the value into the typed lanes.
	e := &encoder{strings: make(map[string]int32)}
	if err := e.walk(value, 0); err != nil {
		return nil, err
	}

	// Each buffer is one compressed block after the header.
	first, stringBytes := e.names()
	second := e.values()
	packedFirst, packedSecond := lz4Literals(first), lz4Literals(second)
	header := e.header(
		stringBytes,
		stored{size: len(first), packed: len(packedFirst)},
		stored{size: len(second), packed: len(packedSecond)},
	)
	out := slices.Concat(header, packedFirst, packedSecond)

	// The bytes of the blobs come last, with an end marker of their own that
	// the engine requires even when there are none.
	if len(e.blobs) != 0 {
		out = binary.LittleEndian.AppendUint32(out, end)
	}
	return out, nil
}

// encoder accumulates the lanes of one value walk.
type encoder struct {
	// strings numbers each distinct string by its first use.
	strings map[string]int32
	// order lists the strings by number.
	order []string
	// types is the type of each value in walk order.
	types []byte
	// lengths is the member count of each object.
	lengths []byte
	// bytes4 and bytes8 are the four- and eight-byte values.
	bytes4, bytes8 []byte
	// objects and arrays count the containers.
	objects, arrays int
	// blobs is the size of each blob.
	blobs []byte
}

// header writes the version 5 header of the walked value, whose strings take
// stringBytes of the first buffer. The blobs are empty, and there are no one-
// or two-byte values.
func (e *encoder) header(stringBytes int, first, second stored) []byte {
	// Write the format, then the compression and its frame size.
	out := binary.LittleEndian.AppendUint32(nil, magic)
	out = append(out, genericFormat[:]...)
	out = binary.LittleEndian.AppendUint32(out, compressionLZ4)
	out = binary.LittleEndian.AppendUint16(out, 0)
	out = binary.LittleEndian.AppendUint16(out, frameSize)

	// Write the counts and sizes in the order version 5 declares them.
	out = appendFields(out, stringBytes, 1, 0, len(e.types))
	out = binary.LittleEndian.AppendUint16(out, uint16(e.objects))
	out = binary.LittleEndian.AppendUint16(out, uint16(e.arrays))
	return appendFields(
		out,
		first.size+second.size, first.packed+second.packed,
		len(e.blobs)/4, 0, 0, 0,
		first.size, first.packed, second.size, second.packed,
		0, 0, len(e.bytes4)/4, len(e.bytes8)/8,
		0, e.objects, e.arrays, 0,
	)
}

// appendFields appends each field to b as 4 bytes.
func appendFields(b []byte, fields ...int) []byte {
	for _, field := range fields {
		b = binary.LittleEndian.AppendUint32(b, uint32(field))
	}
	return b
}

// names returns the first buffer, the strings and then their count, with how
// many bytes the strings take.
func (e *encoder) names() ([]byte, int) {
	// Each string ends in a zero byte.
	var buffer []byte
	for _, text := range e.order {
		buffer = append(append(buffer, text...), 0)
	}
	size := len(buffer)

	// The count follows at the next multiple of 4.
	return binary.LittleEndian.AppendUint32(pad(buffer, 4), uint32(len(e.order))), size
}

// values returns the second buffer: the object sizes, then each lane at its
// alignment, then the types, the sizes of the blobs and the end marker.
func (e *encoder) values() []byte {
	buffer := slices.Concat(e.lengths, e.bytes4)
	if len(e.bytes8) != 0 {
		buffer = append(pad(buffer, 8), e.bytes8...)
	}
	return binary.LittleEndian.AppendUint32(slices.Concat(buffer, e.types, e.blobs), end)
}

// walk appends value and everything it holds.
func (e *encoder) walk(value any, depth int) error {
	if depth > maxDepth {
		return errors.New("KeyValues3 value nests too deeply")
	}

	// Append the scalar or container value is.
	switch v := value.(type) {
	case nil:
		e.types = append(e.types, kindNull)
	case bool:
		kind := byte(kindFalse)
		if v {
			kind = kindTrue
		}
		e.types = append(e.types, kind)
	case string:
		e.types = append(e.types, kindString)
		e.bytes4 = binary.LittleEndian.AppendUint32(e.bytes4, uint32(e.text(v)))
	case Resource:
		// The flag follows the type it marks.
		e.types = append(e.types, kindString|kindFlagged, flagResource)
		e.bytes4 = binary.LittleEndian.AppendUint32(e.bytes4, uint32(e.text(string(v))))
	case int:
		e.integer(int64(v))
	case int8:
		e.integer(int64(v))
	case int16:
		e.integer(int64(v))
	case int32:
		e.integer(int64(v))
	case int64:
		e.integer(v)
	case uint8:
		e.integer(int64(v))
	case uint16:
		e.integer(int64(v))
	case uint32:
		e.integer(int64(v))
	case uint:
		e.unsigned(uint64(v))
	case uint64:
		e.unsigned(v)
	case float32:
		e.double(float64(v))
	case float64:
		e.double(v)
	case Blob:
		if v.Size != 0 || len(v.Data) != 0 {
			return errors.New("KeyValues3 cannot encode a blob that holds bytes")
		}
		e.types = append(e.types, kindBlob)
		e.blobs = binary.LittleEndian.AppendUint32(e.blobs, 0)
	case []any:
		return e.array(v, depth)
	case map[string]any:
		object := make(Object, 0, len(v))
		for _, key := range slices.Sorted(maps.Keys(v)) {
			object = append(object, Member{Key: key, Value: v[key]})
		}
		return e.object(object, depth)
	case Object:
		return e.object(v, depth)
	default:
		return errors.Errorf("KeyValues3 cannot hold a %T", value)
	}
	return nil
}

// array appends an array and its items.
func (e *encoder) array(items []any, depth int) error {
	// Its length takes the 4-byte lane.
	e.types = append(e.types, kindArray)
	e.arrays++
	e.bytes4 = binary.LittleEndian.AppendUint32(e.bytes4, uint32(len(items)))

	// Its items follow, each with its own type.
	for _, item := range items {
		if err := e.walk(item, depth+1); err != nil {
			return err
		}
	}
	return nil
}

// object appends an object and its members.
func (e *encoder) object(members Object, depth int) error {
	// Its size takes the lane of the objects' own.
	e.types = append(e.types, kindObject)
	e.objects++
	e.lengths = binary.LittleEndian.AppendUint32(e.lengths, uint32(len(members)))

	// Its members follow, each name before its value.
	for _, member := range members {
		e.bytes4 = binary.LittleEndian.AppendUint32(e.bytes4, uint32(e.text(member.Key)))
		if err := e.walk(member.Value, depth+1); err != nil {
			return err
		}
	}
	return nil
}

// integer appends a signed integer as int32, uint32 or int64.
func (e *encoder) integer(v int64) {
	switch {
	case v >= math.MinInt32 && v <= math.MaxInt32:
		e.types = append(e.types, kindInt32)
		e.bytes4 = binary.LittleEndian.AppendUint32(e.bytes4, uint32(int32(v)))
	case v >= 0 && v <= math.MaxUint32:
		e.types = append(e.types, kindUint32)
		e.bytes4 = binary.LittleEndian.AppendUint32(e.bytes4, uint32(v))
	default:
		e.types = append(e.types, kindInt64)
		e.bytes8 = binary.LittleEndian.AppendUint64(e.bytes8, uint64(v))
	}
}

// unsigned appends an unsigned integer, as uint64 when no signed type holds
// it.
func (e *encoder) unsigned(v uint64) {
	if v <= math.MaxInt64 {
		e.integer(int64(v))
		return
	}
	e.types = append(e.types, kindUint64)
	e.bytes8 = binary.LittleEndian.AppendUint64(e.bytes8, v)
}

// double appends a float64.
func (e *encoder) double(v float64) {
	e.types = append(e.types, kindDouble)
	e.bytes8 = binary.LittleEndian.AppendUint64(e.bytes8, math.Float64bits(v))
}

// text returns the id of a string, numbering it on first use; the empty
// string is -1.
func (e *encoder) text(s string) int32 {
	if s == "" {
		return -1
	}
	id, ok := e.strings[s]
	if !ok {
		id = int32(len(e.order))
		e.strings[s] = id
		e.order = append(e.order, s)
	}
	return id
}

// lz4Literals encodes data as one LZ4 block of literals. Every LZ4 decoder
// reads it, and the small resources this package writes gain little from
// matches.
func lz4Literals(data []byte) []byte {
	// The token holds the literal length up to 15; longer lengths continue in
	// bytes of 255 and a remainder.
	const tokenMax = 15
	out := []byte{byte(min(len(data), tokenMax) << 4)}
	if len(data) >= tokenMax {
		rest := len(data) - tokenMax
		for ; rest >= 255; rest -= 255 {
			out = append(out, 255)
		}
		out = append(out, byte(rest))
	}
	return append(out, data...)
}

// pad appends zeros to b up to a multiple of alignment.
func pad(b []byte, alignment int) []byte {
	for len(b)%alignment != 0 {
		b = append(b, 0)
	}
	return b
}
