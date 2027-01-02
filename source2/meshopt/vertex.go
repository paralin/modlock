// Package meshopt decodes standalone meshoptimizer v0 and v1 compressed vertex
// (0xA0|v) and index (0xE0|v) streams without external native or WASM decoders.
package meshopt

import (
	"encoding/binary"
	"math/bits"

	"github.com/pkg/errors"
)

const (
	vertexHeaderMagic   = 0xa0
	vertexBlockMaxBytes = 8192
	vertexBlockMaxVerts = 256
	vertexGroupSize     = 16
	maxVertexSize       = 256
)

// DecodeVertexBuffer decodes a meshoptimizer v0 or v1 compressed vertex stream
// into a flat vertexCount * vertexSize byte buffer.
func DecodeVertexBuffer(vertexCount, vertexSize int, data []byte) ([]byte, error) {
	// Validate arguments and header magic/version.
	if vertexCount < 0 || vertexSize <= 0 || vertexSize > maxVertexSize || vertexSize%4 != 0 {
		return nil, errors.Errorf("meshopt: invalid vertex layout count=%d size=%d", vertexCount, vertexSize)
	}
	if vertexCount == 0 {
		return nil, nil
	}
	if len(data) < 1 {
		return nil, errors.New("meshopt: truncated vertex header")
	}
	header := data[0]
	if header&0xf0 != vertexHeaderMagic {
		return nil, errors.Errorf("meshopt: invalid vertex header 0x%02x", header)
	}
	version := int(header & 0x0f)
	if version > 1 {
		return nil, errors.Errorf("meshopt: unsupported vertex codec version %d", version)
	}

	// Decode blocks of at most 8,192 bytes or 256 vertices in 16-byte groups.
	out := make([]byte, vertexCount*vertexSize)
	var lastVertex [maxVertexSize]byte
	blockSize := vertexBlockSize(vertexSize)
	pos := 1
	var colBuf [vertexBlockMaxVerts]byte
	var colBuf1 [vertexBlockMaxVerts]byte
	var colBuf2 [vertexBlockMaxVerts]byte
	var colBuf3 [vertexBlockMaxVerts]byte

	for offset := 0; offset < vertexCount; offset += blockSize {
		count := min(vertexCount-offset, blockSize)
		var err error
		if version == 0 {
			pos, err = decodeVertexBlockV0(data, pos, out[offset*vertexSize:], count, vertexSize, &lastVertex, &colBuf)
		} else {
			pos, err = decodeVertexBlockV1(data, pos, out[offset*vertexSize:], count, vertexSize, &lastVertex, &colBuf, &colBuf1, &colBuf2, &colBuf3)
		}
		if err != nil {
			return nil, err
		}
	}
	if pos != len(data) {
		return nil, errors.Errorf("meshopt: trailing vertex bytes (%d unread)", len(data)-pos)
	}
	return out, nil
}

// vertexBlockSize returns the number of vertices per codec block for vertexSize.
func vertexBlockSize(vertexSize int) int {
	result := vertexBlockMaxBytes / vertexSize
	result &^= vertexGroupSize - 1
	if result < vertexGroupSize {
		return vertexGroupSize
	}
	return min(result, vertexBlockMaxVerts)
}

// decodeVertexBlockV0 decodes one v0 vertex block using per-byte 8-bit zigzag deltas.
func decodeVertexBlockV0(
	data []byte, pos int, out []byte, count, vertexSize int,
	lastVertex *[maxVertexSize]byte, buf *[vertexBlockMaxVerts]byte,
) (int, error) {
	aligned := (count + vertexGroupSize - 1) &^ (vertexGroupSize - 1)
	for k := range vertexSize {
		var err error
		pos, err = decodeBytes(data, pos, buf[:aligned])
		if err != nil {
			return 0, err
		}
		p := lastVertex[k]
		for i := range count {
			p += unzigzag8(buf[i])
			out[i*vertexSize+k] = p
		}
		lastVertex[k] = p
	}
	return pos, nil
}

// decodeVertexBlockV1 decodes one v1 vertex block with per-4-byte channel control
// modes: 0=constant, 1=byte zigzag deltas, 2=u16 zigzag deltas, 3=rotated-XOR deltas.
func decodeVertexBlockV1(
	data []byte, pos int, out []byte, count, vertexSize int,
	lastVertex *[maxVertexSize]byte,
	b0, b1, b2, b3 *[vertexBlockMaxVerts]byte,
) (int, error) {
	aligned := (count + vertexGroupSize - 1) &^ (vertexGroupSize - 1)
	channels := vertexSize / 4
	ctrlSize := (channels + 3) / 4
	if pos+ctrlSize > len(data) {
		return 0, errors.New("meshopt: truncated v1 channel control")
	}
	ctrl := data[pos : pos+ctrlSize]
	pos += ctrlSize

	for ch := range channels {
		mode := (ctrl[ch/4] >> ((ch % 4) * 2)) & 3
		base := ch * 4
		switch mode {
		case 0:
			// Constant channel: copy lastVertex bytes verbatim.
			for i := range count {
				copy(out[i*vertexSize+base:i*vertexSize+base+4], lastVertex[base:base+4])
			}
		case 1:
			// Four independent 8-bit zigzag delta byte streams.
			for j := range 4 {
				var err error
				pos, err = decodeBytes(data, pos, b0[:aligned])
				if err != nil {
					return 0, err
				}
				p := lastVertex[base+j]
				for i := range count {
					p += unzigzag8(b0[i])
					out[i*vertexSize+base+j] = p
				}
				lastVertex[base+j] = p
			}
		case 2:
			// Two 16-bit little-endian zigzag delta streams.
			for pair := range 2 {
				var err error
				pos, err = decodeBytes(data, pos, b0[:aligned])
				if err != nil {
					return 0, err
				}
				pos, err = decodeBytes(data, pos, b1[:aligned])
				if err != nil {
					return 0, err
				}
				off := base + pair*2
				p := binary.LittleEndian.Uint16(lastVertex[off : off+2])
				for i := range count {
					raw := uint16(b0[i]) | (uint16(b1[i]) << 8)
					p += unzigzag16(raw)
					binary.LittleEndian.PutUint16(out[i*vertexSize+off:i*vertexSize+off+2], p)
				}
				binary.LittleEndian.PutUint16(lastVertex[off:off+2], p)
			}
		case 3:
			// 32-bit rotated-XOR delta channel: 1 rotation byte followed by 4 byte streams.
			if pos >= len(data) {
				return 0, errors.New("meshopt: truncated v1 xor rotation byte")
			}
			rot := int(data[pos] & 31)
			pos++
			var err error
			if pos, err = decodeBytes(data, pos, b0[:aligned]); err != nil {
				return 0, err
			}
			if pos, err = decodeBytes(data, pos, b1[:aligned]); err != nil {
				return 0, err
			}
			if pos, err = decodeBytes(data, pos, b2[:aligned]); err != nil {
				return 0, err
			}
			if pos, err = decodeBytes(data, pos, b3[:aligned]); err != nil {
				return 0, err
			}
			p := binary.LittleEndian.Uint32(lastVertex[base : base+4])
			for i := range count {
				delta := uint32(b0[i]) | (uint32(b1[i]) << 8) | (uint32(b2[i]) << 16) | (uint32(b3[i]) << 24)
				p ^= bits.RotateLeft32(delta, rot)
				binary.LittleEndian.PutUint32(out[i*vertexSize+base:i*vertexSize+base+4], p)
			}
			binary.LittleEndian.PutUint32(lastVertex[base:base+4], p)
		}
	}
	return pos, nil
}

// decodeBytes unpacks 16-byte groups preceded by a 2-bit-per-group header.
func decodeBytes(data []byte, pos int, out []byte) (int, error) {
	groups := len(out) / vertexGroupSize
	hdrSize := (groups + 3) / 4
	if pos+hdrSize > len(data) {
		return 0, errors.New("meshopt: truncated byte group header")
	}
	hdr := data[pos : pos+hdrSize]
	pos += hdrSize

	for g := range groups {
		bitsLog2 := (hdr[g/4] >> ((g % 4) * 2)) & 3
		dst := out[g*vertexGroupSize : (g+1)*vertexGroupSize]
		switch bitsLog2 {
		case 0:
			clear(dst)
		case 1:
			// 2 bits per byte (4 bytes -> 16 values).
			if pos+4 > len(data) {
				return 0, errors.New("meshopt: truncated 2-bit group")
			}
			for j := range 4 {
				v := data[pos+j]
				dst[j*4+0] = (v >> 6) & 3
				dst[j*4+1] = (v >> 4) & 3
				dst[j*4+2] = (v >> 2) & 3
				dst[j*4+3] = v & 3
			}
			pos += 4
		case 2:
			// 4 bits per byte (8 bytes -> 16 values).
			if pos+8 > len(data) {
				return 0, errors.New("meshopt: truncated 4-bit group")
			}
			for j := range 8 {
				v := data[pos+j]
				dst[j*2+0] = (v >> 4) & 15
				dst[j*2+1] = v & 15
			}
			pos += 8
		case 3:
			// 8 bits per byte (16 bytes verbatim).
			if pos+16 > len(data) {
				return 0, errors.New("meshopt: truncated 8-bit group")
			}
			copy(dst, data[pos:pos+16])
			pos += 16
		}
	}
	return pos, nil
}

// unzigzag8 decodes an unsigned zigzag-encoded 8-bit delta.
func unzigzag8(v byte) byte {
	return byte(-(int8(v & 1)) ^ int8(v>>1))
}

// unzigzag16 decodes an unsigned zigzag-encoded 16-bit delta.
func unzigzag16(v uint16) uint16 {
	return uint16(-(int16(v & 1)) ^ int16(v>>1))
}
