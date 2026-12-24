package vconsole

import (
	"bytes"
	"encoding/binary"
	"io"

	"github.com/pkg/errors"
)

// Tag names a packet's kind: four ASCII characters.
type Tag [4]byte

// String returns the tag's four characters.
func (t Tag) String() string { return string(t[:]) }

// The tags of the packets this package sends or reads.
var (
	// TagInfo describes the game; the game sends it first.
	TagInfo = Tag{'A', 'I', 'N', 'F'}
	// TagChannels lists log channels.
	TagChannels = Tag{'C', 'H', 'A', 'N'}
	// TagPrint carries one log line.
	TagPrint = Tag{'P', 'R', 'N', 'T'}
	// TagConVars lists console variables and commands with their values.
	TagConVars = Tag{'C', 'V', 'R', 'B'}
	// TagConVar is one console variable as older builds send it.
	TagConVar = Tag{'C', 'V', 'A', 'R'}
	// TagCommand runs console text.
	TagCommand = Tag{'C', 'M', 'N', 'D'}
	// TagPing asks for a TagPong with the same payload.
	TagPing = Tag{'P', 'I', 'N', 'G'}
	// TagPong answers a TagPing.
	TagPong = Tag{'P', 'O', 'N', 'G'}
	// TagScreenshot asks for, and carries, a picture of the last frame.
	TagScreenshot = Tag{'B', 'U', 'G', 'S'}
)

// The version each packet carries in its header. A command instead carries
// the version of the game's own TagInfo.
const (
	// DefaultVersion is the version of most packets in current builds.
	DefaultVersion = 212
	// PingVersion is the version of TagPing and TagPong.
	PingVersion = 1
	// ScreenshotVersion is the version of TagScreenshot.
	ScreenshotVersion = 3
)

// HeaderSize is the length of the header ahead of each payload: the tag, a
// big-endian version, a big-endian length that counts the header, and an
// unused handle.
const HeaderSize = 12

// MaxPacket is the longest packet either side may send, with its header.
const MaxPacket = 8 << 20

// readBuffer is how much one read from the connection may return. The full
// variable list is hundreds of kilobytes.
const readBuffer = 64 << 10

// keptPayload is the largest payload buffer kept between packets.
const keptPayload = 1 << 20

// Packet is one packet without its header.
type Packet struct {
	// Tag names the packet's kind.
	Tag Tag
	// Version is the version of the packet's layout.
	Version uint16
	// Payload is the packet's contents.
	Payload []byte
}

// AppendPacket appends packet with its header to data.
func AppendPacket(data []byte, packet Packet) []byte {
	// Write the header, whose length counts itself, then the payload.
	data = append(data, packet.Tag[:]...)
	data = binary.BigEndian.AppendUint16(data, packet.Version)
	data = binary.BigEndian.AppendUint32(data, uint32(HeaderSize+len(packet.Payload)))
	data = append(data, 0, 0)
	return append(data, packet.Payload...)
}

// Reader reads packets from a stream.
type Reader struct {
	// from is the stream, whose reads the caller buffers.
	from io.Reader
	// payload is reused by every packet but a screenshot.
	payload []byte
}

// NewReader returns a reader of the packets in from.
func NewReader(from io.Reader) *Reader {
	return &Reader{from: from}
}

// Next reads the next packet. Its payload is valid until the following call,
// except a screenshot's, which the caller may keep, so a picture is never
// copied.
func (r *Reader) Next() (Packet, error) {
	// Read the header. A length out of range leaves nothing to resume from.
	var header [HeaderSize]byte
	if _, err := io.ReadFull(r.from, header[:]); err != nil {
		return Packet{}, err
	}
	packet := Packet{Tag: Tag(header[:4]), Version: binary.BigEndian.Uint16(header[4:])}
	length := binary.BigEndian.Uint32(header[6:])
	if length < HeaderSize || length > MaxPacket {
		return Packet{}, errors.Errorf("packet %q has the impossible length %d", packet.Tag, length)
	}

	// Read the payload.
	size := int(length) - HeaderSize
	switch {
	case packet.Tag == TagScreenshot:
		packet.Payload = make([]byte, size)
	case size > keptPayload:
		packet.Payload = make([]byte, size)
	default:
		if size > cap(r.payload) {
			r.payload = make([]byte, max(size, 4<<10))
		}
		packet.Payload = r.payload[:size]
	}
	if _, err := io.ReadFull(r.from, packet.Payload); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return Packet{}, err
	}
	return packet, nil
}

// text returns the text of a field up to its first NUL, or all of it. What
// follows the NUL may be garbage.
func text(field []byte) string {
	if end := bytes.IndexByte(field, 0); end >= 0 {
		field = field[:end]
	}
	return string(bytes.ToValidUTF8(field, []byte("\uFFFD")))
}
