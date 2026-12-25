package kv3

import (
	"bytes"
	"encoding/binary"
	"math"

	"github.com/pkg/errors"
)

// decoder reads one KeyValues3 buffer's values in order. Each read past the
// end of a lane yields zero and records errTruncated, so a value walk ends
// with one error check.
type decoder struct {
	// strings are the buffer's strings, indexed by id.
	strings []string
	// current are the lanes scalar values read from: main, or auxiliary
	// for the items of an auxiliary array.
	current *lanes
	// main are the lanes that hold string ids, container lengths and the
	// scalars outside auxiliary arrays.
	main *lanes
	// auxiliary are the lanes an auxiliary array reads its scalar items from.
	auxiliary *lanes
	// objects are the remaining object sizes.
	objects []byte
	// inlineObjects reads each object's size from the 4-byte lane instead,
	// as version 4 stores it.
	inlineObjects bool
	// types are the remaining type bytes.
	types []byte
	// blobs are the remaining blob sizes.
	blobs []byte
	// payload is the remaining blob bytes, in the order the blobs are read,
	// or nil when they could not be read.
	payload []byte
	// limit is the memory the strings and values may still take.
	limit *Limit
	// err is the first error the walk met.
	err error
}

// readTail reads where a buffer's types lie, from typesAt to typesEnd, and the
// sizes of its blobs after them. It returns what follows the end marker: the
// packed sizes of an LZ4 payload's blocks.
func (d *decoder) readTail(buffer []byte, typesAt, typesEnd, blobs int) ([]byte, error) {
	// The end marker follows the sizes.
	endAt := typesEnd + 4*blobs
	if blobs < 0 || typesEnd < typesAt || endAt+4 > len(buffer) {
		return nil, errTruncated
	}
	if binary.LittleEndian.Uint32(buffer[endAt:]) != end {
		return nil, errors.New("KeyValues3 data has no end marker")
	}

	// Keep the types and the sizes for root to read.
	d.types, d.blobs = buffer[typesAt:typesEnd], buffer[typesEnd:endAt]
	return buffer[endAt+4:], nil
}

// root reads the root value and everything it holds.
func (d *decoder) root(main, auxiliary *lanes) (any, error) {
	d.current, d.main, d.auxiliary = main, main, auxiliary
	value := d.value(d.kind(), 0)
	if d.err != nil {
		return nil, d.err
	}
	return value, nil
}

// take returns the next width bytes of the current lane with the given
// index, or nil once it runs out.
func (d *decoder) take(index int) []byte {
	// A lane shorter than its width has run out.
	lane := &d.current[index]
	width := 1 << index
	if len(*lane) < width {
		d.fail(errTruncated)
		return nil
	}

	// Consume the value.
	value := (*lane)[:width]
	*lane = (*lane)[width:]
	return value
}

// u8 reads the next 1-byte value.
func (d *decoder) u8() uint8 {
	if value := d.take(0); value != nil {
		return value[0]
	}
	return 0
}

// u16 reads the next 2-byte value.
func (d *decoder) u16() uint16 {
	if value := d.take(1); value != nil {
		return binary.LittleEndian.Uint16(value)
	}
	return 0
}

// u32 reads the next 4-byte value.
func (d *decoder) u32() uint32 {
	if value := d.take(2); value != nil {
		return binary.LittleEndian.Uint32(value)
	}
	return 0
}

// u64 reads the next 8-byte value.
func (d *decoder) u64() uint64 {
	if value := d.take(3); value != nil {
		return binary.LittleEndian.Uint64(value)
	}
	return 0
}

// length reads a string id or container length, which always come from the
// main lanes, from the 1-byte lane when short or the 4-byte lane.
func (d *decoder) length(short bool) int {
	// Read from the main lanes, then go back to the current ones.
	saved := d.current
	d.current = d.main
	defer func() { d.current = saved }()

	// A short one takes one byte.
	if short {
		return int(d.u8())
	}
	return int(int32(d.u32()))
}

// readStrings reads the buffer's count strings from the 1-byte lane.
func (d *decoder) readStrings(count int) {
	// Each string holds at least its terminator.
	count = max(count, 0)
	if count > len(d.current[0]) {
		d.fail(errTruncated)
	}
	if !d.charge(count, stringCost) {
		return
	}

	// Read each string.
	d.strings = make([]string, 0, count)
	for range count {
		text, ok := d.cstring()
		if !ok {
			return
		}
		d.strings = append(d.strings, text)
	}
}

// cstring reads a null-terminated string from the 1-byte lane.
func (d *decoder) cstring() (string, bool) {
	// The string ends at the lane's next zero byte.
	lane := &d.current[0]
	length := bytes.IndexByte(*lane, 0)
	if length < 0 {
		d.fail(errTruncated)
	}
	if !d.charge(length, 1) {
		return "", false
	}

	// Consume the string and its terminator.
	text := string((*lane)[:length])
	*lane = (*lane)[length+1:]
	return text, true
}

// pop takes the next 4-byte size from a table such as the object or blob
// sizes.
func (d *decoder) pop(table *[]byte) int {
	if len(*table) < 4 {
		d.fail(errTruncated)
		return 0
	}
	size := int(int32(binary.LittleEndian.Uint32(*table)))
	*table = (*table)[4:]
	return size
}

// blob reads the next blob's size and takes its bytes from the payload.
func (d *decoder) blob() Blob {
	// Keep the size of a blob whose bytes are missing.
	size := d.pop(&d.blobs)
	if size < 0 || size > len(d.payload) {
		return Blob{Size: size}
	}

	// Take the bytes, capped so an append does not reach the next blob's.
	data := d.payload[:size:size]
	d.payload = d.payload[size:]
	return Blob{Size: size, Data: data}
}

// kind reads the next type, skipping its flag and reserved bytes.
func (d *decoder) kind() byte {
	// Each type is one byte; a set high bit adds a flag byte and the next
	// bit a reserved byte.
	if len(d.types) == 0 {
		d.fail(errTruncated)
		return 0
	}
	kind := d.types[0]
	skip := 1
	if kind&kindFlagged != 0 {
		skip++
	}
	if kind&kindReserved != 0 {
		skip++
	}

	// Move past the type and the bytes it adds.
	if len(d.types) < skip {
		d.fail(errTruncated)
		return 0
	}
	d.types = d.types[skip:]
	return kind & kindMask
}

// text resolves a string id; -1 names the empty string.
func (d *decoder) text(id int32) string {
	if id == -1 {
		return ""
	}
	if id < 0 || int(id) >= len(d.strings) {
		d.fail(errors.Errorf("KeyValues3 data names missing string %d", id))
		return ""
	}
	return d.strings[id]
}

// value reads one value of kind at the given nesting depth, whose place its
// container has charged.
func (d *decoder) value(kind byte, depth int) any {
	// Stop at the first error or past the nesting bound.
	if d.err != nil {
		return nil
	}
	if depth > maxDepth {
		d.fail(errors.New("KeyValues3 data nests too deeply"))
		return nil
	}

	// Read the scalar or container the type names.
	switch kind {
	case kindNull:
		return nil
	case kindBool:
		return d.u8() == 1
	case kindInt64:
		return int64(d.u64())
	case kindUint64:
		return d.u64()
	case kindDouble:
		return math.Float64frombits(d.u64())
	case kindString:
		d.charge(1, headerCost)
		return d.text(int32(d.length(false)))
	case kindBlob:
		d.charge(1, headerCost)
		return d.blob()
	case kindArray:
		return d.items(d.length(false), 0, depth, d.main)
	case kindObject:
		return d.object(depth)
	case kindTypedArray:
		return d.items(d.length(false), d.kind(), depth, d.main)
	case kindInt32:
		return int64(int32(d.u32()))
	case kindUint32:
		return int64(d.u32())
	case kindTrue:
		return true
	case kindFalse:
		return false
	case kindInt64Zero, kindZero:
		return int64(0)
	case kindInt64One, kindOne:
		return int64(1)
	case kindDoubleZero:
		return float64(0)
	case kindDoubleOne:
		return float64(1)
	case kindFloat:
		return float64(math.Float32frombits(d.u32()))
	case kindInt16:
		return int64(int16(d.u16()))
	case kindUint16:
		return int64(d.u16())
	case kindInt8:
		return int64(int8(d.u8()))
	case kindUint8:
		return int64(d.u8())
	case kindShortArray:
		return d.items(d.length(true), d.kind(), depth, d.main)
	case kindAuxiliaryArray:
		// An auxiliary array reads its scalar items from the auxiliary
		// lanes; their strings and containers still read from the main ones.
		length := d.length(true)
		return d.items(length, d.kind(), depth, d.auxiliary)
	default:
		d.fail(errors.Errorf("Unknown KeyValues3 type %d", kind))
		return nil
	}
}

// items reads an array of length values, each of the type item, or each
// with its own type when item is zero, reading their scalars from scalars.
func (d *decoder) items(length int, item byte, depth int, scalars *lanes) []any {
	// Charge every item before making room for them.
	if !d.charge(1, headerCost) || !d.charge(length, valueCost) {
		return nil
	}
	saved := d.current
	defer func() { d.current = saved }()
	items := make([]any, 0, length)

	// Read each item, up to the first error.
	for range length {
		if d.err != nil {
			return nil
		}
		kind := item
		if kind == 0 {
			kind = d.kind()
		}
		d.current = scalars
		items = append(items, d.value(kind, depth+1))
	}
	return items
}

// object reads an object, whose size comes from the object size table, or
// from the 4-byte lane in version 4, and whose keys are string ids.
func (d *decoder) object(depth int) map[string]any {
	// Read the size and charge every member before making room for them.
	var length int
	if d.inlineObjects {
		length = d.length(false)
	} else {
		length = d.pop(&d.objects)
	}
	if !d.charge(1, objectCost) || !d.charge(length, memberCost) {
		return nil
	}

	// Each member is a type, a key and a value, read from the main lanes, up
	// to the first error.
	saved := d.current
	defer func() { d.current = saved }()
	object := make(map[string]any, length)
	for range length {
		if d.err != nil {
			return nil
		}
		d.current = d.main
		kind := d.kind()
		key := d.text(int32(d.length(false)))
		object[key] = d.value(kind, depth+1)
	}
	return object
}

// charge takes the cost of count parts from the limit, and reports whether
// the walk may make them.
func (d *decoder) charge(count, cost int) bool {
	if d.err == nil {
		d.err = d.limit.charge(count, cost)
	}
	return d.err == nil
}

// fail records the first error of the walk.
func (d *decoder) fail(err error) {
	if d.err == nil {
		d.err = err
	}
}
