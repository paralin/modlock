// Package resource reads and writes the container of a Source 2 compiled
// resource, such as a .vxml_c layout or a .vents_c entity lump: a header and
// a table of tagged blocks, each holding one part of the resource.
package resource

import (
	"encoding/binary"
	"slices"

	"github.com/pkg/errors"
)

// headerVersion is the container header version Write gives a resource.
const headerVersion = 12

// headerSize is the length of the header before the block table.
const headerSize = 16

// entrySize is the length of a block's entry in the table: its tag, its offset
// counted from the offset field itself, and its size.
const entrySize = 12

// errTruncated reports a resource whose table or blocks run past its end.
var errTruncated = errors.New("The resource is truncated")

// Block is one tagged part of a resource, such as its DATA block.
type Block struct {
	// Tag is the block's four-letter tag, such as "DATA" or "RED2".
	Tag string
	// Data is the block's contents.
	Data []byte
}

// Read returns the blocks of a resource in table order. Each block's Data
// aliases resource.
func Read(resource []byte) ([]Block, error) {
	// Bound the table by the resource before allocating for it.
	if len(resource) < headerSize {
		return nil, errTruncated
	}
	table := 8 + int(binary.LittleEndian.Uint32(resource[8:]))
	count := int(binary.LittleEndian.Uint32(resource[12:]))
	if table < 0 || count < 0 || count > len(resource)/entrySize || table+count*entrySize > len(resource) {
		return nil, errTruncated
	}

	// Slice each block out of the resource.
	blocks := make([]Block, count)
	for i := range blocks {
		at := table + i*entrySize
		start := at + 4 + int(binary.LittleEndian.Uint32(resource[at+4:]))
		size := int(binary.LittleEndian.Uint32(resource[at+8:]))
		if start < 0 || size < 0 || start+size > len(resource) {
			return nil, errTruncated
		}
		blocks[i] = Block{Tag: string(resource[at : at+4]), Data: resource[start : start+size]}
	}
	return blocks, nil
}

// Find returns the contents of the first block tagged tag, and whether there
// is one.
func Find(blocks []Block, tag string) ([]byte, bool) {
	i := slices.IndexFunc(blocks, func(block Block) bool { return block.Tag == tag })
	if i < 0 {
		return nil, false
	}
	return blocks[i].Data, true
}

// ReadBlock reads the contents of the block tagged tag from a resource.
func ReadBlock(resource []byte, tag string) ([]byte, error) {
	// Read the table, then find the block in it.
	blocks, err := Read(resource)
	if err != nil {
		return nil, err
	}
	data, ok := Find(blocks, tag)
	if !ok {
		return nil, errors.Errorf("The resource has no %s block", tag)
	}
	return data, nil
}

// Write encodes blocks as a resource of the given type version, each block on
// a 16-byte boundary after the table, as the resource compiler places them.
func Write(version uint16, blocks []Block) ([]byte, error) {
	// Write the header, whose size field waits for the end.
	out := make([]byte, 4, headerSize)
	out = binary.LittleEndian.AppendUint16(out, headerVersion)
	out = binary.LittleEndian.AppendUint16(out, version)
	out = binary.LittleEndian.AppendUint32(out, 8)
	out = binary.LittleEndian.AppendUint32(out, uint32(len(blocks)))

	// Write the table, giving each block the next aligned place.
	end := headerSize + len(blocks)*entrySize
	for _, block := range blocks {
		if len(block.Tag) != 4 {
			return nil, errors.Errorf("Block tag %q is not four letters", block.Tag)
		}
		out = append(out, block.Tag...)
		start := align(end)
		out = binary.LittleEndian.AppendUint32(out, uint32(start-len(out)))
		out = binary.LittleEndian.AppendUint32(out, uint32(len(block.Data)))
		end = start + len(block.Data)
	}

	// Write the blocks, then the size of it all.
	out = slices.Grow(out, end-len(out))
	for _, block := range blocks {
		out = append(out, make([]byte, align(len(out))-len(out))...)
		out = append(out, block.Data...)
	}
	binary.LittleEndian.PutUint32(out, uint32(len(out)))
	return out, nil
}

// align rounds offset up to a 16-byte boundary.
func align(offset int) int { return (offset + 15) &^ 15 }
