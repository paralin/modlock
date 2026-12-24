package kv3

import (
	"encoding/binary"
	"runtime"
	"testing"
)

// TestDecodeBudget refuses arrays that nest claims of millions of values in a
// few bytes, charging each claim before allocating for it.
func TestDecodeBudget(t *testing.T) {
	// Nest typed arrays, each claiming every value the budget allows.
	const depth = 64
	var lane, types []byte
	for range depth {
		lane = binary.LittleEndian.AppendUint32(lane, maxFreeValues)
		types = append(types, byte(kindTypedArray))
	}
	data := stored(lane, append(types, byte(kindNull)))

	// Only the first claim fits, so the rest allocate nothing.
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := Decode(data)
	runtime.ReadMemStats(&after)
	if size := after.TotalAlloc - before.TotalAlloc; err == nil || size > maxFreeValues*16+1<<20 {
		t.Fatalf("Decode allocated %d bytes: %v", size, err)
	}
}

// stored builds uncompressed version 5 data of a four-byte lane and types.
func stored(lane, types []byte) []byte {
	// The first buffer holds only its string count, of zero.
	second := binary.LittleEndian.AppendUint32(append(lane, types...), endMarker)
	data := make([]byte, headerSize5, headerSize5+4+len(second))
	for at, field := range map[int]int{0: magic5, 32: 1, 40: len(types), 72: 4, 80: len(second), 96: len(lane) / 4} {
		binary.LittleEndian.PutUint32(data[at:], uint32(field))
	}
	return append(append(data, 0, 0, 0, 0), second...)
}
