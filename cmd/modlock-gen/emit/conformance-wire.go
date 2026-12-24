package emit

import (
	"encoding/binary"
	"maps"
	"math"
	"slices"

	"github.com/paralin/modlock/cmd/modlock-gen/schema"
)

// wireMessage holds the fields a message sets by their numbers. Each value is a
// uint64, written as a varint; a fixed32 or fixed64; a string or bytes; a packed
// list; or another wireMessage.
type wireMessage map[int32][]any

type (
	// fixed32 is a value of four bytes.
	fixed32 uint32
	// fixed64 is a value of eight bytes.
	fixed64 uint64
	// packed is a list of varints in one field.
	packed []uint64
)

// scalar returns value as a field of f's type holds it.
func scalar(f *schema.Field, value float64) any {
	switch f.Kind {
	case "float":
		return fixed32(math.Float32bits(float32(value)))
	case "double":
		return fixed64(math.Float64bits(value))
	case "fixed32":
		return fixed32(value)
	case "fixed64":
		return fixed64(value)
	}
	return uint64(value)
}

// join adds what from sets to m. A message both set is joined, a list grows, and
// any other value of from replaces m's. It changes neither message's values.
func (m wireMessage) join(from wireMessage, lists func(number int32) bool) wireMessage {
	for number, values := range from {
		into, ok := first(m[number]).(wireMessage)
		more, also := first(values).(wireMessage)
		switch {
		case lists(number):
			m[number] = slices.Concat(m[number], values)
		case ok && also:
			// The sample keeps its own message.
			into = maps.Clone(into)
			maps.Copy(into, more)
			m[number] = []any{into}
		default:
			m[number] = values
		}
	}
	return m
}

// first returns the first of values, or nil.
func first(values []any) any {
	if len(values) == 0 {
		return nil
	}
	return values[0]
}

// encode returns the bytes of m, its fields in the order of their numbers.
func (m wireMessage) encode() []byte {
	// The wire types of a tag.
	const varint, eight, delimited, four = 0, 1, 2, 5

	// Write each field under its tag.
	var out []byte
	for _, number := range slices.Sorted(maps.Keys(m)) {
		tag := func(kind uint64) { out = binary.AppendUvarint(out, uint64(number)<<3|kind) }
		block := func(data []byte) {
			tag(delimited)
			out = append(binary.AppendUvarint(out, uint64(len(data))), data...)
		}
		for _, value := range m[number] {
			switch v := value.(type) {
			case uint64:
				tag(varint)
				out = binary.AppendUvarint(out, v)
			case fixed32:
				tag(four)
				out = binary.LittleEndian.AppendUint32(out, uint32(v))
			case fixed64:
				tag(eight)
				out = binary.LittleEndian.AppendUint64(out, uint64(v))
			case string:
				block([]byte(v))
			case packed:
				var list []byte
				for _, each := range v {
					list = binary.AppendUvarint(list, each)
				}
				block(list)
			case wireMessage:
				block(v.encode())
			}
		}
	}
	return out
}
