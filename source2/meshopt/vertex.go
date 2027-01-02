// Package meshopt decodes standalone meshoptimizer v0 and v1 compressed vertex
// (0xA0|v) and index (0xE0|v) streams without external native or WASM decoders.
package meshopt

import (
	"encoding/binary"
	"math/bits"

	"github.com/pkg/errors"
)

const (
	vertexHeaderMagic    = 0xa0
	vertexBlockMaxBytes  = 8192
	vertexBlockMaxVerts  = 256
	vertexGroupSize      = 16
	byteGroupDecodeLimit = 24
	tailMinSizeV0        = 32
	tailMinSizeV1        = 24
	maxVertexSize        = 256
)

var (
	bitsV0 = [4]int{0, 2, 4, 8}
	bitsV1 = [5]int{0, 1, 2, 4, 8}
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

	// Read tail: initial last_vertex (and v1 channel descriptors) live at the end of the buffer.
	tailSize := vertexSize
	tailMin := tailMinSizeV0
	if version == 1 {
		tailSize += vertexSize / 4
		tailMin = tailMinSizeV1
	}
	tailPad := max(tailSize, tailMin)
	if len(data)-1 < tailPad {
		return nil, errors.New("meshopt: truncated vertex tail")
	}
	tail := data[len(data)-tailSize:]
	var lastVertex [maxVertexSize]byte
	copy(lastVertex[:vertexSize], tail[:vertexSize])
	var channels []byte
	if version == 1 {
		channels = tail[vertexSize:]
	}

	// Decode blocks of at most 8,192 bytes or 256 vertices in 16-byte groups.
	out := make([]byte, vertexCount*vertexSize)
	blockSize := vertexBlockSize(vertexSize)
	pos := 1
	var buf [vertexBlockMaxVerts*4 + vertexGroupSize]byte

	for offset := 0; offset < vertexCount; offset += blockSize {
		count := min(vertexCount-offset, blockSize)
		var err error
		pos, err = decodeVertexBlock(data, pos, out[offset*vertexSize:], count, vertexSize, &lastVertex, channels, version, &buf)
		if err != nil {
			return nil, err
		}
	}
	if len(data)-pos != tailPad {
		return nil, errors.Errorf("meshopt: trailing vertex bytes (remaining=%d want=%d)", len(data)-pos, tailPad)
	}
	return out, nil
}

// vertexBlockSize returns the number of vertices per codec block for vertexSize.
func vertexBlockSize(vertexSize int) int {
	result := (vertexBlockMaxBytes / vertexSize) &^ (vertexGroupSize - 1)
	if result < vertexBlockMaxVerts {
		return result
	}
	return vertexBlockMaxVerts
}

// decodeVertexBlock decodes one v0 or v1 vertex block into out.
func decodeVertexBlock(
	data []byte, pos int, out []byte, count, vertexSize int,
	lastVertex *[maxVertexSize]byte, channels []byte, version int,
	buf *[vertexBlockMaxVerts*4 + vertexGroupSize]byte,
) (int, error) {
	aligned := (count + vertexGroupSize - 1) &^ (vertexGroupSize - 1)

	// In v1, each 4-byte channel begins with a per-block control byte.
	controlSize := 0
	if version == 1 {
		controlSize = vertexSize / 4
	}
	if len(data)-pos < controlSize {
		return 0, errors.New("meshopt: truncated v1 block control bytes")
	}
	control := data[pos : pos+controlSize]
	pos += controlSize

	for k := 0; k < vertexSize; k += 4 {
		var ctrlByte byte
		if version == 1 {
			ctrlByte = control[k/4]
		}
		for j := range 4 {
			ctrl := int((ctrlByte >> (j * 2)) & 3)
			dst := buf[j*count:]
			switch ctrl {
			case 3:
				// Literal encoding: count verbatim bytes.
				if len(data)-pos < count {
					return 0, errors.New("meshopt: truncated literal vertex lane")
				}
				copy(dst[:count], data[pos:pos+count])
				pos += count
			case 2:
				// Zero encoding: count zero bytes.
				clear(dst[:count])
			default:
				var bitTable []int
				if version == 0 {
					bitTable = bitsV0[:]
				} else {
					bitTable = bitsV1[ctrl : ctrl+4]
				}
				var err error
				pos, err = decodeBytes(data, pos, dst[:aligned], bitTable)
				if err != nil {
					return 0, err
				}
			}
		}

		var channel byte
		if version == 1 {
			channel = channels[k/4]
		}
		switch channel & 3 {
		case 0:
			decodeDeltas4U8(buf[:count*4], out, k, count, vertexSize, lastVertex[k:k+4])
		case 1:
			decodeDeltas4U16(buf[:count*4], out, k, count, vertexSize, lastVertex[k:k+4])
		case 2:
			rot := int((32 - (channel >> 4)) & 31)
			decodeDeltas4U32Xor(buf[:count*4], out, k, count, vertexSize, lastVertex[k:k+4], rot)
		default:
			return 0, errors.Errorf("meshopt: invalid v1 channel type %d", channel&3)
		}
	}

	// Carry the last decoded vertex of this block into the next block.
	copy(lastVertex[:vertexSize], out[(count-1)*vertexSize:count*vertexSize])
	return pos, nil
}

// decodeDeltas4U8 reconstructs four 8-bit zigzag delta byte lanes.
func decodeDeltas4U8(buf, out []byte, col, count, vertexSize int, last []byte) {
	for j := range 4 {
		p := last[j]
		off := col + j
		lane := buf[j*count:]
		for i := range count {
			p += unzigzag8(lane[i])
			out[off] = p
			off += vertexSize
		}
	}
}

// decodeDeltas4U16 reconstructs two 16-bit little-endian zigzag delta lanes.
func decodeDeltas4U16(buf, out []byte, col, count, vertexSize int, last []byte) {
	for pair := range 2 {
		p := binary.LittleEndian.Uint16(last[pair*2 : pair*2+2])
		off := col + pair*2
		lo := buf[(pair*2)*count:]
		hi := buf[(pair*2+1)*count:]
		for i := range count {
			v := uint16(lo[i]) | (uint16(hi[i]) << 8)
			p += unzigzag16(v)
			binary.LittleEndian.PutUint16(out[off:off+2], p)
			off += vertexSize
		}
	}
}

// decodeDeltas4U32Xor reconstructs one 32-bit rotated-XOR delta lane.
func decodeDeltas4U32Xor(buf, out []byte, col, count, vertexSize int, last []byte, rot int) {
	p := binary.LittleEndian.Uint32(last[0:4])
	off := col
	b0, b1, b2, b3 := buf[0:count], buf[count:count*2], buf[count*2:count*3], buf[count*3:count*4]
	for i := range count {
		v := uint32(b0[i]) | (uint32(b1[i]) << 8) | (uint32(b2[i]) << 16) | (uint32(b3[i]) << 24)
		p ^= bits.RotateLeft32(v, rot)
		binary.LittleEndian.PutUint32(out[off:off+4], p)
		off += vertexSize
	}
}

// decodeBytes unpacks 16-byte groups preceded by a 2-bit-per-group header.
func decodeBytes(data []byte, pos int, out []byte, bitTable []int) (int, error) {
	groups := len(out) / vertexGroupSize
	hdrSize := (groups + 3) / 4
	if len(data)-pos < hdrSize {
		return 0, errors.New("meshopt: truncated byte group header")
	}
	hdr := data[pos : pos+hdrSize]
	pos += hdrSize

	for g := range groups {
		if len(data)-pos < byteGroupDecodeLimit {
			return 0, errors.New("meshopt: truncated byte group payload")
		}
		bitsk := (hdr[g/4] >> ((g % 4) * 2)) & 3
		var err error
		pos, err = decodeBytesGroup(data, pos, out[g*vertexGroupSize:(g+1)*vertexGroupSize], bitTable[bitsk])
		if err != nil {
			return 0, err
		}
	}
	return pos, nil
}

// decodeBytesGroup decodes one 16-byte group of 0, 1, 2, 4, or 8-bit values
// with inline escape bytes for saturated codes.
func decodeBytesGroup(data []byte, pos int, dst []byte, bitWidth int) (int, error) {
	switch bitWidth {
	case 0:
		clear(dst)
		return pos, nil
	case 1:
		// 2 bytes of 8 1-bit flags (LSB first); 1-bits consume a following escape byte.
		varPos := pos + 2
		for b := range 2 {
			v := data[pos+b]
			for bit := range 8 {
				if (v>>bit)&1 != 0 {
					dst[b*8+bit] = data[varPos]
					varPos++
				} else {
					dst[b*8+bit] = 0
				}
			}
		}
		return varPos, nil
	case 2:
		// 4 bytes of 4 2-bit values (MSB first); value 3 consumes an escape byte.
		varPos := pos + 4
		for b := range 4 {
			v := data[pos+b]
			for j := range 4 {
				enc := (v >> (6 - j*2)) & 3
				if enc == 3 {
					dst[b*4+j] = data[varPos]
					varPos++
				} else {
					dst[b*4+j] = enc
				}
			}
		}
		return varPos, nil
	case 4:
		// 8 bytes of 2 4-bit values (MSB first); value 15 consumes an escape byte.
		varPos := pos + 8
		for b := range 8 {
			v := data[pos+b]
			hi := (v >> 4) & 15
			if hi == 15 {
				dst[b*2] = data[varPos]
				varPos++
			} else {
				dst[b*2] = hi
			}
			lo := v & 15
			if lo == 15 {
				dst[b*2+1] = data[varPos]
				varPos++
			} else {
				dst[b*2+1] = lo
			}
		}
		return varPos, nil
	case 8:
		copy(dst, data[pos:pos+16])
		return pos + 16, nil
	default:
		return 0, errors.Errorf("meshopt: unexpected group bit width %d", bitWidth)
	}
}

// unzigzag8 decodes an unsigned zigzag-encoded 8-bit delta.
func unzigzag8(v byte) byte {
	return byte(-(int8(v & 1)) ^ int8(v>>1))
}

// unzigzag16 decodes an unsigned zigzag-encoded 16-bit delta.
func unzigzag16(v uint16) uint16 {
	return uint16(-(int16(v & 1)) ^ int16(v>>1))
}
