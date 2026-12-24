package texture

import "encoding/binary"

// blockBits is a 16 byte block read or written in bit order, low bits first.
// Each take and put rotates the block, so 128 bits put into it land in order.
type blockBits struct {
	// low holds the next 64 bits.
	low uint64
	// high holds the bits after them.
	high uint64
}

// readBits returns the bits of a block.
func readBits(block []byte) blockBits {
	return blockBits{binary.LittleEndian.Uint64(block), binary.LittleEndian.Uint64(block[8:])}
}

// take removes the next n bits, fewer than 64.
func (b *blockBits) take(n int) int {
	value := b.low & (1<<n - 1)
	b.put(0, n)
	return int(value)
}

// put adds n bits behind the block's last.
func (b *blockBits) put(value uint64, n int) {
	b.low = b.low>>n | b.high<<(64-n)
	b.high = b.high>>n | value<<(64-n)
}

// write stores the block, once 128 bits were put.
func (b *blockBits) write(block []byte) {
	binary.LittleEndian.PutUint64(block, b.low)
	binary.LittleEndian.PutUint64(block[8:], b.high)
}
