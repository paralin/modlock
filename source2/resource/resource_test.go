package resource

import (
	"bytes"
	"testing"
)

// TestWrite reads back the blocks Write places, each on a 16-byte boundary,
// and refuses every truncation of the resource.
func TestWrite(t *testing.T) {
	// Write blocks whose sizes leave padding between them.
	blocks := []Block{{"RED2", []byte("edit")}, {"DATA", bytes.Repeat([]byte{7}, 17)}, {"LaCo", []byte("tree")}}
	compiled, err := Write(3, blocks)
	if err != nil {
		t.Fatal(err)
	}
	read, err := Read(compiled)
	if err != nil || len(read) != len(blocks) {
		t.Fatalf("read %d blocks: %v", len(read), err)
	}
	for i, block := range read {
		at := cap(compiled) - cap(block.Data)
		if block.Tag != blocks[i].Tag || !bytes.Equal(block.Data, blocks[i].Data) || at%16 != 0 {
			t.Errorf("block %d reads as %s %q at %d", i, block.Tag, block.Data, at)
		}
	}

	// The last block reaches the end, so any cut loses part of it.
	for size := range compiled {
		if _, err := Read(compiled[:size]); err == nil {
			t.Fatalf("Read accepted the resource cut to %d bytes", size)
		}
	}

	// A missing block and a tag of the wrong length name their errors.
	if _, err := ReadBlock(compiled, "PHYS"); err == nil {
		t.Error("read a block the resource does not hold")
	}
	if _, err := Write(3, []Block{{Tag: "LONGER"}}); err == nil {
		t.Error("wrote a tag of six letters")
	}
}
