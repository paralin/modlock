package meshopt

import (
	"encoding/binary"

	"github.com/pkg/errors"
)

const (
	indexHeaderMagic = 0xe0
	indexTailSize    = 16
)

// DecodeIndexBuffer decodes a meshoptimizer v0 or v1 compressed triangle index
// stream into a flat little-endian index buffer with indexSize bytes per index
// (2 for uint16 or 4 for uint32).
func DecodeIndexBuffer(indexCount, indexSize int, data []byte) ([]byte, error) {
	// Validate arguments and stream header.
	if indexCount < 0 || indexCount%3 != 0 || (indexSize != 2 && indexSize != 4) {
		return nil, errors.Errorf("meshopt: invalid index layout count=%d size=%d", indexCount, indexSize)
	}
	if indexCount == 0 {
		return nil, nil
	}
	triCount := indexCount / 3
	if len(data) < 1+triCount+indexTailSize {
		return nil, errors.New("meshopt: truncated index buffer")
	}
	header := data[0]
	if header&0xf0 != indexHeaderMagic {
		return nil, errors.Errorf("meshopt: invalid index header 0x%02x", header)
	}
	version := int(header & 0x0f)
	if version > 1 {
		return nil, errors.Errorf("meshopt: unsupported index codec version %d", version)
	}

	// Partition the buffer into per-triangle codes, extra varint data, and the 16-byte tail table.
	codes := data[1 : 1+triCount]
	extra := data[1+triCount : len(data)-indexTailSize]
	codeauxTable := data[len(data)-indexTailSize:]
	extraPos := 0

	// Initialize 16-edge FIFO and 16-vertex FIFO to ^uint32(0), matching meshoptimizer.
	var edgeFIFO [16][2]uint32
	var vertexFIFO [16]uint32
	for i := range 16 {
		edgeFIFO[i] = [2]uint32{^uint32(0), ^uint32(0)}
		vertexFIFO[i] = ^uint32(0)
	}
	edgeOffset := 0
	vertexOffset := 0
	var next, last uint32
	fecMax := byte(15)
	if version >= 1 {
		fecMax = 13
	}

	pushEdge := func(a, b uint32) {
		edgeFIFO[edgeOffset&15] = [2]uint32{a, b}
		edgeOffset++
	}
	pushVertex := func(v uint32) {
		vertexFIFO[vertexOffset&15] = v
		vertexOffset++
	}

	out := make([]byte, indexCount*indexSize)
	writeTri := func(triIdx int, a, b, c uint32) {
		off := triIdx * 3 * indexSize
		if indexSize == 2 {
			binary.LittleEndian.PutUint16(out[off:], uint16(a))
			binary.LittleEndian.PutUint16(out[off+2:], uint16(b))
			binary.LittleEndian.PutUint16(out[off+4:], uint16(c))
		} else {
			binary.LittleEndian.PutUint32(out[off:], a)
			binary.LittleEndian.PutUint32(out[off+4:], b)
			binary.LittleEndian.PutUint32(out[off+8:], c)
		}
	}

	for tri := range triCount {
		codetri := codes[tri]
		if codetri < 0xf0 {
			// Edge-reuse triangle: edge from 16-edge FIFO + third vertex from FIFO/next/last/varint.
			fe := int(codetri >> 4)
			edge := edgeFIFO[(edgeOffset-1-fe)&15]
			a, b := edge[0], edge[1]
			fec := codetri & 15

			var c uint32
			if fec < fecMax {
				cf := vertexFIFO[(vertexOffset-1-int(fec))&15]
				if fec == 0 {
					c = next
					next++
					pushVertex(c)
				} else {
					c = cf
				}
			} else {
				// fec * 2 - 27 maps 13 -> -1 (last-1) and 14 -> +1 (last+1); 15 reads varint delta.
				if fec != 15 {
					c = last + uint32(int32(fec)*2-27)
				} else {
					var err error
					c, extraPos, err = decodeIndexDelta(extra, extraPos, last)
					if err != nil {
						return nil, err
					}
				}
				last = c
				pushVertex(c)
			}

			pushEdge(c, b)
			pushEdge(a, c)
			writeTri(tri, a, b, c)
			continue
		}

		// Fast path: read codeaux from the 16-byte tail table.
		if codetri < 0xfe {
			codeaux := codeauxTable[codetri&15]
			feb := codeaux >> 4
			fec := codeaux & 15

			a := next
			next++

			bf := vertexFIFO[(vertexOffset-int(feb))&15]
			var b uint32
			if feb == 0 {
				b = next
				next++
			} else {
				b = bf
			}

			cf := vertexFIFO[(vertexOffset-int(fec))&15]
			var c uint32
			if fec == 0 {
				c = next
				next++
			} else {
				c = cf
			}

			writeTri(tri, a, b, c)
			pushVertex(a)
			if feb == 0 {
				pushVertex(b)
			}
			if fec == 0 {
				pushVertex(c)
			}
			pushEdge(b, a)
			pushEdge(c, b)
			pushEdge(a, c)
			continue
		}

		// Slow path: read an explicit codeaux byte from the extra stream.
		if extraPos >= len(extra) {
			return nil, errors.New("meshopt: truncated index codeaux")
		}
		codeaux := extra[extraPos]
		extraPos++

		fea := byte(0)
		if codetri != 0xfe {
			fea = 15
		}
		feb := codeaux >> 4
		fec := codeaux & 15

		// codeaux == 0 in slow path resets next to 0.
		if codeaux == 0 {
			next = 0
		}

		var a, b, c uint32
		if fea == 0 {
			a = next
			next++
		}
		if feb == 0 {
			b = next
			next++
		} else {
			b = vertexFIFO[(vertexOffset-int(feb))&15]
		}
		if fec == 0 {
			c = next
			next++
		} else {
			c = vertexFIFO[(vertexOffset-int(fec))&15]
		}

		var err error
		if fea == 15 {
			if a, extraPos, err = decodeIndexDelta(extra, extraPos, last); err != nil {
				return nil, err
			}
			last = a
		}
		if feb == 15 {
			if b, extraPos, err = decodeIndexDelta(extra, extraPos, last); err != nil {
				return nil, err
			}
			last = b
		}
		if fec == 15 {
			if c, extraPos, err = decodeIndexDelta(extra, extraPos, last); err != nil {
				return nil, err
			}
			last = c
		}

		writeTri(tri, a, b, c)
		pushVertex(a)
		if feb == 0 || feb == 15 {
			pushVertex(b)
		}
		if fec == 0 || fec == 15 {
			pushVertex(c)
		}
		pushEdge(b, a)
		pushEdge(c, b)
		pushEdge(a, c)
	}

	if extraPos != len(extra) {
		return nil, errors.Errorf("meshopt: trailing index data (%d unread)", len(extra)-extraPos)
	}
	return out, nil
}

// decodeIndexDelta reads a zigzag-encoded varint delta relative to last.
func decodeIndexDelta(data []byte, pos int, last uint32) (uint32, int, error) {
	v, nextPos, err := decodeVByte(data, pos)
	if err != nil {
		return 0, 0, err
	}
	d := (v >> 1) ^ uint32(-int32(v&1))
	return last + d, nextPos, nil
}

// decodeVByte reads a 7-bit little-endian varint from data at pos.
func decodeVByte(data []byte, pos int) (uint32, int, error) {
	if pos >= len(data) {
		return 0, 0, errors.New("meshopt: truncated vbyte")
	}
	lead := uint32(data[pos])
	pos++
	if lead < 128 {
		return lead, pos, nil
	}
	result := lead & 127
	shift := uint(7)
	for {
		if pos >= len(data) || shift >= 32 {
			return 0, 0, errors.New("meshopt: malformed vbyte")
		}
		group := uint32(data[pos])
		pos++
		result |= (group & 127) << shift
		shift += 7
		if group < 128 {
			return result, pos, nil
		}
	}
}
