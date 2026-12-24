package kv3

import (
	"encoding/binary"

	"github.com/klauspost/compress/zstd"
	"github.com/pierrec/lz4/v4"
	"github.com/pkg/errors"
)

// blobPayload unpacks every blob's bytes from packed, which ends with an end
// marker: stored as they are, as one Zstandard frame, or as LZ4 blocks of at
// most h.frame bytes each whose packed sizes are the 2-byte entries of chunks.
// It returns nil when the payload cannot be read, so the blobs keep only
// their sizes, and ErrLimit when the payload is past the limit.
func (l *Limit) blobPayload(h packing, packed, chunks []byte) ([]byte, error) {
	// Leave out the end marker.
	if len(packed) >= 4 && binary.LittleEndian.Uint32(packed[len(packed)-4:]) == end {
		packed = packed[:len(packed)-4]
	}
	if h.compression == compressionLZ4 {
		return l.lz4Payload(packed, chunks, h.blobSize, h.frame)
	}

	// Stored and Zstandard payloads unpack like a buffer.
	out, err := l.unpack(h.compression, packed, h.blobSize)
	if errors.Is(err, ErrLimit) {
		return nil, err
	}
	if err != nil || len(out) < h.blobSize {
		return nil, nil
	}
	return out[:h.blobSize], nil
}

// lz4Window is how far back an LZ4 block may refer.
const lz4Window = 64 << 10

// lz4Payload is blobPayload for LZ4: blocks that follow one another, each of
// which may refer back into the bytes before it. size is the payload's length
// and frame the most a block unpacks to, or zero for one block.
func (l *Limit) lz4Payload(packed, chunks []byte, size, frame int) ([]byte, error) {
	// Make room for the whole payload.
	if size < 0 {
		return nil, nil
	}
	if err := l.charge(size, 1); err != nil {
		return nil, err
	}
	if frame <= 0 {
		frame = size
	}

	// Unpack each block after the last.
	out := make([]byte, 0, size)
	for ; len(chunks) >= 2; chunks = chunks[2:] {
		n := int(binary.LittleEndian.Uint16(chunks))
		if n > len(packed) {
			return nil, nil
		}
		dict := out[max(0, len(out)-lz4Window):]
		got, err := lz4.UncompressBlockWithDict(packed[:n], out[len(out):min(size, len(out)+frame)], dict)
		if err != nil {
			return nil, nil
		}
		out, packed = out[:len(out)+got], packed[n:]
	}
	if len(out) != size {
		return nil, nil
	}
	return out, nil
}

// unpack decompresses one buffer into size bytes, charging them first.
func (l *Limit) unpack(compression int, packed []byte, size int) ([]byte, error) {
	// An uncompressed buffer is its own bytes.
	if size < 0 {
		return nil, errTruncated
	}
	if compression == compressionNone {
		return packed, nil
	}

	// Any other unpacks into memory of its own.
	if err := l.charge(size, 1); err != nil {
		return nil, err
	}
	switch compression {
	case compressionLZ4:
		out := make([]byte, size)
		n, err := lz4.UncompressBlock(packed, out)
		if err != nil {
			return nil, errors.Wrap(err, "Decompress KeyValues3 data")
		}
		if n != size {
			return nil, errTruncated
		}
		return out, nil
	case compressionZstd:
		// The frame may claim any size and window, so the reader fills the
		// charged buffer and grows no other.
		decoder, err := zstd.NewReader(nil, zstd.WithDecodeAllCapLimit(true))
		if err != nil {
			return nil, err
		}
		defer decoder.Close()
		out, err := decoder.DecodeAll(packed, make([]byte, 0, size))
		if err != nil {
			return nil, errors.Wrap(err, "Decompress KeyValues3 data")
		}
		if len(out) != size {
			return nil, errTruncated
		}
		return out, nil
	default:
		return nil, errors.Errorf("Unknown KeyValues3 compression %d", compression)
	}
}
