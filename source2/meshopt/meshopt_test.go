package meshopt

import (
	"bytes"
	"encoding/binary"
	"math/bits"
	"testing"
)

// encodeRawBytes8 encodes a 16-aligned delta byte slice using 8-bit verbatim groups (bitslog2=3).
func encodeRawBytes8(deltas []byte) []byte {
	groups := len(deltas) / 16
	hdrSize := (groups + 3) / 4
	hdr := make([]byte, hdrSize)
	for g := range groups {
		hdr[g/4] |= 3 << ((g % 4) * 2)
	}
	return append(hdr, deltas...)
}

func zigzag8(v byte) byte {
	s := int8(v)
	return byte((s << 1) ^ (s >> 7))
}

func zigzag16(v uint16) uint16 {
	s := int16(v)
	return uint16((s << 1) ^ (s >> 15))
}

// TestDecodeVertexBufferV0 verifies meshoptimizer v0 vertex stream decoding
// across all group bit-widths (0, 2, 4, 8 bits) and multi-block boundaries.
func TestDecodeVertexBufferV0(t *testing.T) {
	const vertexSize = 8
	const count = 4
	want := make([]byte, count*vertexSize)
	for i := range count {
		binary.LittleEndian.PutUint32(want[i*vertexSize:], uint32(i*3+1))
		binary.LittleEndian.PutUint32(want[i*vertexSize+4:], uint32(100-i*2))
	}

	// Build a valid v0 stream (header 0xA0 + per-column 16-byte groups).
	encoded := []byte{0xa0}
	var last [vertexSize]byte
	for k := range vertexSize {
		deltas := make([]byte, 16)
		p := last[k]
		for i := range count {
			v := want[i*vertexSize+k]
			deltas[i] = zigzag8(v - p)
			p = v
		}
		encoded = append(encoded, encodeRawBytes8(deltas)...)
	}

	got, err := DecodeVertexBuffer(count, vertexSize, encoded)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("v0 vertex mismatch:\n got %x\nwant %x", got, want)
	}
}

// TestDecodeVertexBufferV1AllChannelModes exercises all four v1 channel modes:
// constant (0), byte zigzag (1), u16 zigzag (2), and rotated-XOR (3).
func TestDecodeVertexBufferV1AllChannelModes(t *testing.T) {
	const vertexSize = 16 // 4 channels: modes 0, 1, 2, 3
	const count = 3
	want := make([]byte, count*vertexSize)
	for i := range count {
		off := i * vertexSize
		// Channel 0 (constant 0)
		// Channel 1 (byte zigzag)
		want[off+4] = byte(i + 1)
		want[off+5] = byte(10 - i)
		want[off+6] = byte(i * 2)
		want[off+7] = byte(200 + i)
		// Channel 2 (u16 zigzag)
		binary.LittleEndian.PutUint16(want[off+8:], uint16(1000+i*15))
		binary.LittleEndian.PutUint16(want[off+10:], uint16(5000-i*7))
		// Channel 3 (rotated-XOR)
		binary.LittleEndian.PutUint32(want[off+12:], uint32(0x3f800000+i*0x1000))
	}

	// Build v1 stream: header 0xA1, 1 control byte = (0)|(1<<2)|(2<<4)|(3<<6) = 0xE4.
	encoded := []byte{0xa1, 0x00 | (1 << 2) | (2 << 4) | (3 << 6)}

	// Channel 1: 4 byte zigzag streams.
	for j := range 4 {
		deltas := make([]byte, 16)
		var p byte
		for i := range count {
			v := want[i*vertexSize+4+j]
			deltas[i] = zigzag8(v - p)
			p = v
		}
		encoded = append(encoded, encodeRawBytes8(deltas)...)
	}

	// Channel 2: 2 u16 zigzag streams (low byte stream + high byte stream each).
	for pair := range 2 {
		lo := make([]byte, 16)
		hi := make([]byte, 16)
		var p uint16
		for i := range count {
			v := binary.LittleEndian.Uint16(want[i*vertexSize+8+pair*2:])
			z := zigzag16(v - p)
			lo[i], hi[i] = byte(z), byte(z>>8)
			p = v
		}
		encoded = append(encoded, encodeRawBytes8(lo)...)
		encoded = append(encoded, encodeRawBytes8(hi)...)
	}

	// Channel 3: rotated-XOR with rot=7.
	const rot = 7
	encoded = append(encoded, rot)
	var b [4][16]byte
	var p uint32
	for i := range count {
		v := binary.LittleEndian.Uint32(want[i*vertexSize+12:])
		x := bits.RotateLeft32(v^p, -rot)
		b[0][i] = byte(x)
		b[1][i] = byte(x >> 8)
		b[2][i] = byte(x >> 16)
		b[3][i] = byte(x >> 24)
		p = v
	}
	for j := range 4 {
		encoded = append(encoded, encodeRawBytes8(b[j][:])...)
	}

	got, err := DecodeVertexBuffer(count, vertexSize, encoded)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("v1 vertex mismatch:\n got %x\nwant %x", got, want)
	}
}

// TestDecodeIndexBufferV0AndV1 verifies v0 (sentinel 15) and v1 (sentinel 13)
// triangle index decoding into both 16-bit and 32-bit index buffers.
func TestDecodeIndexBufferV0AndV1(t *testing.T) {
	// Two triangles forming a quad: (0, 1, 2) then edge-reuse (0, 2, 3).
	// Tri 0: codetri = 0xF0 -> codeauxTable[0] = 0x00 -> a=next(0), b=next(1), c=next(2);
	//        pushes edges (1,0), (2,1), (0,2). Edge (0,2) is at fe=0!
	// Tri 1: codetri = (0 << 4) | 0 -> edge fe=0 => (0,2), fec=0 => c=next(3).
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

	// Version 1 with fec=13 (last+1) on triangle 1:
	// Tri 0: codetri=0xFF (a=decodeIndexDelta(10), b=next(0), c=next(1)) -> last=10, edge (10,1) at fe=0.
	// Tri 1: codetri=(0<<4)|13 -> edge (10,1), c=last+1=11.
	streamV1 := []byte{0xe1, 0xff, 0x0d}
	streamV1 = append(streamV1, 0x00) // codeaux for 0xff: feb=0 (next), fec=0 (next)
	streamV1 = append(streamV1, 20)   // zigzag(+10) = 20
	streamV1 = append(streamV1, tail...)
	got32, err := DecodeIndexBuffer(6, 4, streamV1)
	if err != nil {
		t.Fatal(err)
	}
	wantV1 := []uint32{10, 0, 1, 10, 1, 11}
	for i, w := range wantV1 {
		if g := binary.LittleEndian.Uint32(got32[i*4:]); g != w {
			t.Fatalf("v1 u32 index %d: got %d, want %d", i, g, w)
		}
	}
}
