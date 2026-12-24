package kv3

import (
	"bytes"
	"encoding/binary"
	"math"

	"github.com/pkg/errors"
)

// errBudget reports a buffer that claims more values than its size allows.
var errBudget = errors.New("KeyValues3 data holds too many values")

// lanes are a buffer's unread 1-, 2-, 4- and 8-byte values, by the logarithm
// of their width.
type lanes [4][]byte

// split cuts the lanes out of buffer from offset, each aligned to its width
// when it holds values, and returns where they end.
func (l *lanes) split(buffer []byte, offset int, counts [4]int) (int, error) {
	for i, count := range counts {
		width := 1 << i
		if count < 0 || count > len(buffer) {
			return 0, errTruncated
		}
		if count > 0 {
			offset = (offset + width - 1) &^ (width - 1)
		}
		end := offset + count*width
		if end > len(buffer) {
			return 0, errTruncated
		}
		l[i], offset = buffer[offset:end], end
	}
	return offset, nil
}

// decoder reads one KeyValues3 buffer's values in order. Each read past the
// end of a lane yields zero and records errTruncated, so a value walk ends
// with one error check.
type decoder struct {
	// strings are the buffer's strings, indexed by id.
	strings []string
	// main are the lanes that hold string ids, container lengths and the
	// scalars outside auxiliary arrays.
	main lanes
	// auxiliary are the lanes an auxiliary array reads its scalar items from.
	auxiliary lanes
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
	// budget is how many more values the containers may hold.
	budget int
	// err is the first error the walk met.
	err error
}

// fail records the first error of the walk.
func (d *decoder) fail(err error) {
	if d.err == nil {
		d.err = err
	}
}

// readStrings takes the count null-terminated strings text starts with.
func (d *decoder) readStrings(count int, text *[]byte) error {
	for range count {
		value, rest, ok := bytes.Cut(*text, []byte{0})
		if !ok {
			return errTruncated
		}
		d.strings, *text = append(d.strings, string(value)), rest
	}
	return d.err
}

// readTypes takes the types between two offsets of buffer, then the sizes of
// so many blobs, checks the end marker behind them and returns what follows:
// the packed sizes of an LZ4 payload's blocks.
func (d *decoder) readTypes(buffer []byte, start, end, blobs int) ([]byte, error) {
	// The marker proves the header's counts line up with the buffer.
	marker := end + 4*blobs
	if end < start || blobs < 0 || marker+4 > len(buffer) {
		return nil, errTruncated
	}
	if binary.LittleEndian.Uint32(buffer[marker:]) != endMarker {
		return nil, errors.New("KeyValues3 data has no end marker")
	}
	d.types, d.blobs = buffer[start:end], buffer[end:marker]
	return buffer[marker+4:], nil
}

// next reads the next value of from's lane i.
func (d *decoder) next(from *lanes, i int) uint64 {
	// A lane shorter than its width has run out.
	lane, width := from[i], 1<<i
	if len(lane) < width {
		d.fail(errTruncated)
		return 0
	}

	// Consume the value.
	from[i] = lane[width:]
	switch i {
	case 0:
		return uint64(lane[0])
	case 1:
		return uint64(binary.LittleEndian.Uint16(lane))
	case 2:
		return uint64(binary.LittleEndian.Uint32(lane))
	default:
		return binary.LittleEndian.Uint64(lane)
	}
}

// length reads a container length from the main 4-byte lane.
func (d *decoder) length() int { return int(int32(d.next(&d.main, 2))) }

// size takes the next size from a table, the object or blob sizes.
func (d *decoder) size(table *[]byte) int {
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
	// An unreadable payload leaves the size alone.
	size := d.size(&d.blobs)
	if size < 0 || size > len(d.payload) {
		return Blob{Size: size}
	}

	// Consume the bytes, capped so an append cannot reach the next blob's.
	data := d.payload[:size:size]
	d.payload = d.payload[size:]
	return Blob{Size: size, Data: data}
}

// kind reads the next type. A set high bit adds a flag byte behind it, and the
// next bit a reserved byte; both are dropped.
func (d *decoder) kind() kind {
	// Count the bytes the type takes.
	if len(d.types) == 0 {
		d.fail(errTruncated)
		return 0
	}
	stored := d.types[0]
	width := 1 + int(stored>>7) + int(stored>>6&1)
	if len(d.types) < width {
		d.fail(errTruncated)
		return 0
	}

	// Consume them.
	d.types = d.types[width:]
	return kind(stored & 0x3f)
}

// text reads a string id from the main lanes and resolves it; -1 names the
// empty string.
func (d *decoder) text() string {
	id := d.length()
	if id == -1 {
		return ""
	}
	if id < 0 || id >= len(d.strings) {
		d.fail(errors.Errorf("KeyValues3 data names missing string %d", id))
		return ""
	}
	return d.strings[id]
}

// value reads one value of the kind k, a scalar from the given lanes, at the
// given nesting depth.
func (d *decoder) value(k kind, from *lanes, depth int) any {
	// Stop at the first error or past the nesting bound.
	if depth > maxDepth {
		d.fail(errors.New("KeyValues3 data nests too deeply"))
	}
	if d.err != nil {
		return nil
	}

	// Read the scalar or container the kind names.
	switch k {
	case kindNull:
		return nil
	case kindBool:
		return d.next(from, 0) == 1
	case kindTrue:
		return true
	case kindFalse:
		return false
	case kindInt64:
		return int64(d.next(from, 3))
	case kindInt32:
		return int64(int32(d.next(from, 2)))
	case kindInt16:
		return int64(int16(d.next(from, 1)))
	case kindInt8:
		return int64(int8(d.next(from, 0)))
	case kindUint64:
		return d.next(from, 3)
	case kindUint32:
		return int64(d.next(from, 2))
	case kindUint16:
		return int64(d.next(from, 1))
	case kindUint8:
		return int64(d.next(from, 0))
	case kindInt64Zero, kindInt32Zero:
		return int64(0)
	case kindInt64One, kindInt32One:
		return int64(1)
	case kindDouble:
		return math.Float64frombits(d.next(from, 3))
	case kindFloat:
		return float64(math.Float32frombits(uint32(d.next(from, 2))))
	case kindDoubleZero:
		return float64(0)
	case kindDoubleOne:
		return float64(1)
	case kindString:
		return d.text()
	case kindBlob:
		return d.blob()
	case kindObject:
		return d.object(depth)
	case kindArray:
		return d.items(d.length(), 0, &d.main, depth)
	case kindTypedArray:
		return d.items(d.length(), d.kind(), &d.main, depth)
	case kindShortTypedArray:
		return d.items(int(d.next(&d.main, 0)), d.kind(), &d.main, depth)
	case kindAuxiliaryTypedArray:
		return d.items(int(d.next(&d.main, 0)), d.kind(), &d.auxiliary, depth)
	default:
		d.fail(errors.Errorf("Unknown KeyValues3 type %d", k))
		return nil
	}
}

// claim charges a container's values to the budget before anything is
// allocated for them, and reports whether they fit.
func (d *decoder) claim(length int) bool {
	if length < 0 || length > d.budget {
		d.fail(errBudget)
	}
	d.budget -= length
	return d.err == nil
}

// items reads an array of length values, each of the kind item, or each with
// its own when item is zero, reading their scalars from the given lanes.
func (d *decoder) items(length int, item kind, from *lanes, depth int) []any {
	if !d.claim(length) {
		return nil
	}
	items := make([]any, length)
	for i := range items {
		k := item
		if k == 0 {
			k = d.kind()
		}
		items[i] = d.value(k, from, depth+1)
	}
	return items
}

// object reads an object, each member a type, a key and a value.
func (d *decoder) object(depth int) map[string]any {
	// Its size comes from the object sizes, or in version 4 from the lanes.
	var length int
	if d.inlineObjects {
		length = d.length()
	} else {
		length = d.size(&d.objects)
	}
	if !d.claim(length) {
		return nil
	}

	// Read the members.
	object := make(map[string]any, length)
	for range length {
		k, key := d.kind(), d.text()
		object[key] = d.value(k, &d.main, depth+1)
	}
	return object
}
