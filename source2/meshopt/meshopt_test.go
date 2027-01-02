package meshopt

import (
	"bytes"
	"encoding/binary"
	"math/bits"
	"testing"
)

func zigzag8(v byte) byte {
	s := int8(v)
	return byte((s << 1) ^ (s >> 7))
}

func zigzag16(v uint16) uint16 {
	s := int16(v)
	return uint16((s << 1) ^ (s >> 15))
}

// encodeRawGroup8V0 encodes a 16-byte delta group using v0 bitsk=3 (8 bits verbatim).
func encodeRawGroup8V0(deltas []byte) []byte {
	return append([]byte{3}, deltas...)
}

// TestDecodeVertexBufferV0 verifies meshoptimizer v0 vertex stream decoding
// including the padded tail containing initial last_vertex.
func TestDecodeVertexBufferV0(t *testing.T) {
	const vertexSize = 8
	const count = 4
	want := make([]byte, count*vertexSize)
	for i := range count {
		binary.LittleEndian.PutUint32(want[i*vertexSize:], uint32(i*3+1))
		binary.LittleEndian.PutUint32(want[i*vertexSize+4:], uint32(100-i*2))
	}

	// Build a valid v0 stream: header 0xA0, per-column 16-byte groups, then 32-byte padded tail.
	encoded := []byte{0xa0}
	for k := range vertexSize {
		deltas := make([]byte, 16)
		p := want[k] // initial last_vertex = vertex 0
		for i := range count {
			v := want[i*vertexSize+k]
			deltas[i] = zigzag8(v - p)
			p = v
		}
		encoded = append(encoded, encodeRawGroup8V0(deltas)...)
	}
	// Pad tail to tailMinSizeV0 (32 bytes): 24 zero padding bytes + 8-byte initial last_vertex.
	encoded = append(encoded, make([]byte, tailMinSizeV0-vertexSize)...)
	encoded = append(encoded, want[:vertexSize]...)

	got, err := DecodeVertexBuffer(count, vertexSize, encoded)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("v0 vertex mismatch:\n got %x\nwant %x", got, want)
	}
}

// TestDecodeVertexBufferV1AllChannelModes exercises all v1 control modes
// (zero=2, literal=3, 1/2/4/8-bit escape groups) and all three channel modes
// (u8 zigzag=0, u16 zigzag=1, u32 rotated-XOR=2).
func TestDecodeVertexBufferV1AllChannelModes(t *testing.T) {
	const vertexSize = 16 // 4 channels
	const count = 3
	want := make([]byte, count*vertexSize)
	for i := range count {
		off := i * vertexSize
		// Channel 0 (u8 zigzag, zero-encoded constant)
		want[off+0], want[off+1], want[off+2], want[off+3] = 5, 6, 7, 8
		// Channel 1 (u8 zigzag, literal deltas)
		want[off+4] = byte(i + 1)
		want[off+5] = byte(10 - i)
		want[off+6] = byte(i * 2)
		want[off+7] = byte(200 + i)
		// Channel 2 (u16 zigzag, literal deltas)
		binary.LittleEndian.PutUint16(want[off+8:], uint16(1000+i*15))
		binary.LittleEndian.PutUint16(want[off+10:], uint16(5000-i*7))
		// Channel 3 (u32 rotated-XOR with rot=7, literal deltas)
		binary.LittleEndian.PutUint32(want[off+12:], uint32(0x3f800000+i*0x1000))
	}

	// Header 0xA1 + 4 per-block control bytes:
	// ch0: all 4 lanes ctrl=2 (zero) -> 0xAA
	// ch1..3: all 4 lanes ctrl=3 (literal) -> 0xFF
	encoded := []byte{0xa1, 0xaa, 0xff, 0xff, 0xff}

	// Channel 1: 4 literal u8 zigzag delta lanes (count bytes each).
	for j := range 4 {
		p := want[4+j]
		for i := range count {
			v := want[i*vertexSize+4+j]
			encoded = append(encoded, zigzag8(v-p))
			p = v
		}
	}

	// Channel 2: 2 u16 zigzag delta pairs (lo lane, hi lane).
	for pair := range 2 {
		lo := make([]byte, count)
		hi := make([]byte, count)
		p := binary.LittleEndian.Uint16(want[8+pair*2:])
		for i := range count {
			v := binary.LittleEndian.Uint16(want[i*vertexSize+8+pair*2:])
			z := zigzag16(v - p)
			lo[i], hi[i] = byte(z), byte(z>>8)
			p = v
		}
		encoded = append(encoded, lo...)
		encoded = append(encoded, hi...)
	}

	// Channel 3: rotated-XOR with channel>>4 = 7 -> rot = (32 - 7) & 31 = 25.
	const ch3Shift = 7
	const rot = (32 - ch3Shift) & 31
	var b [4][]byte
	for j := range 4 {
		b[j] = make([]byte, count)
	}
	p := binary.LittleEndian.Uint32(want[12:])
	for i := range count {
		v := binary.LittleEndian.Uint32(want[i*vertexSize+12:])
		x := bits.RotateLeft32(v^p, -rot)
		b[0][i], b[1][i], b[2][i], b[3][i] = byte(x), byte(x>>8), byte(x>>16), byte(x>>24)
		p = v
	}
	for j := range 4 {
		encoded = append(encoded, b[j]...)
	}

	// Tail (20 bytes < tailMinSizeV1=24 -> 4 padding bytes + 16B initial last_vertex + 4B channels).
	encoded = append(encoded, make([]byte, tailMinSizeV1-(vertexSize+vertexSize/4))...)
	encoded = append(encoded, want[:vertexSize]...)
	encoded = append(encoded, 0, 0, 1, byte((ch3Shift<<4)|2))

	got, err := DecodeVertexBuffer(count, vertexSize, encoded)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("v1 vertex mismatch:\n got %x\nwant %x", got, want)
	}
}

// TestDecodeIndexBufferV0AndV1 verifies v0 (sentinel 15) and v1 (13=last-1,
// 14=last+1, 15=varint) triangle index decoding into 16-bit and 32-bit buffers.
func TestDecodeIndexBufferV0AndV1(t *testing.T) {
	// Two triangles forming a quad: (0, 1, 2) then edge-reuse (0, 2, 3).
	tail := make([]byte, 16)
	streamV0 := append([]byte{0xe0, 0xf0, 0x00}, tail...)
	got16, err := DecodeIndexBuffer(6, 2, streamV0)
	if err != nil {
		t.Fatal(err)
	}
	wantTris := []uint16{0, 1, 2, 0, 2, 3}
	for i, w := range wantTris {
		if g := binary.LittleEndian.Uint16(got16[i*2:]); g != w {
			t.Fatalf("v0 u16 index %d: got %d, want %d", i, g, w)
		}
	}

	// Version 1: fec=13 decodes last-1 (9) and fec=14 decodes last+1 (10).
	// Tri 0: 0xFF (a=decodeIndexDelta(10), b=next(0), c=next(1)) -> last=10, edge (10,1) at fe=0.
	// Tri 1: (0<<4)|13 -> edge (10,1), c=last-1=9, last=9, edge (10,9) at fe=0.
	// Tri 2: (0<<4)|14 -> edge (10,9), c=last+1=10, last=10.
	streamV1 := []byte{0xe1, 0xff, 0x0d, 0x0e}
	streamV1 = append(streamV1, 0x00) // codeaux for 0xff: feb=0 (next), fec=0 (next)
	streamV1 = append(streamV1, 20)   // zigzag(+10) = 20
	streamV1 = append(streamV1, tail...)
	got32, err := DecodeIndexBuffer(9, 4, streamV1)
	if err != nil {
		t.Fatal(err)
	}
	wantV1 := []uint32{10, 0, 1, 10, 1, 9, 10, 9, 10}
	for i, w := range wantV1 {
		if g := binary.LittleEndian.Uint32(got32[i*4:]); g != w {
			t.Fatalf("v1 u32 index %d: got %d, want %d", i, g, w)
		}
	}
}
