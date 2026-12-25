// Package sound reads the game's compiled sounds: what each one holds, and its
// audio in a form a browser plays, without transcoding it.
package sound

import (
	"encoding/binary"
	"math"

	"github.com/paralin/modlock/source2/kv3"
	"github.com/paralin/modlock/source2/resource"
	"github.com/pkg/errors"
)

// The encodings of a sound a browser plays, by the names compiled sounds give
// them.
const (
	// MP3 is compressed audio, which a browser plays as it is.
	MP3 = "MP3"
	// PCM8 is samples of eight bits.
	PCM8 = "PCM8"
	// PCM16 is samples of sixteen bits.
	PCM16 = "PCM16"
)

// adpcm is the encoding older sounds may use, which no browser plays.
const adpcm = "ADPCM"

// Sound is what a compiled sound's header says.
type Sound struct {
	// Format is the encoding.
	Format string
	// SampleRate is in samples a second.
	SampleRate uint32
	// Channels is how many channels each sample holds.
	Channels uint32
	// Duration is in seconds.
	Duration float32
	// Unavailable says why the sound has no audio to play, or is empty.
	Unavailable string
}

// Read reads a compiled sound's header, and its audio as MP3 or WAVE. A sound
// no browser plays has no audio, and says why.
func Read(data []byte) (*Sound, []byte, error) {
	// Read the header, which gives the size of the audio.
	blocks, err := resource.Read(data)
	if err != nil {
		return nil, nil, err
	}
	header := packedHeader
	version := binary.LittleEndian.Uint16(data[6:])
	if version >= 5 {
		header = containerHeader
	}
	out, size, err := header(blocks, version)
	if err != nil {
		return nil, nil, err
	}

	// Stop at a sound with nothing to play.
	if out.Unavailable != "" {
		return out, nil, nil
	}
	if out.Format != MP3 && out.Format != PCM8 && out.Format != PCM16 {
		out.Unavailable = "This sound's encoding cannot be previewed. Choose another sound."
		return out, nil, nil
	}

	// The audio follows the resource, whose declared size leaves it out.
	start := uint64(binary.LittleEndian.Uint32(data))
	if size == 0 || start > uint64(len(data)) || uint64(size) > uint64(len(data))-start {
		return nil, nil, errors.New("The sound's audio is missing or truncated")
	}
	audio := data[int(start) : int(start)+int(size)]
	if out.Format == MP3 {
		return out, audio, nil
	}
	if out.SampleRate == 0 || out.Channels == 0 || out.Channels > 8 {
		return nil, nil, errors.New("The sound has an invalid sample rate or channel count")
	}
	return out, wave(out, audio), nil
}

// containerHeader reads the header of a sound of version 5 or later, which
// keeps it with its voice container in CTRL, and the size of its audio.
func containerHeader(blocks []resource.Block, _ uint16) (*Sound, uint32, error) {
	// Read the container.
	block, ok := resource.Find(blocks, "CTRL")
	if !ok {
		return nil, 0, errors.New("no CTRL block")
	}
	decoded, err := kv3.Decode(block)
	if err != nil {
		return nil, 0, err
	}
	container, _ := decoded.(map[string]any)

	// Take the one sound it holds.
	sound, ok := container["m_vSound"].(map[string]any)
	if !ok {
		return &Sound{Unavailable: "This sound combines other sounds. Choose a sound file to preview."}, 0, nil
	}
	format, _ := sound["m_nFormat"].(string)
	return &Sound{
		Format:     format,
		SampleRate: uint32(kv3.Number(sound["m_nRate"])),
		Channels:   uint32(kv3.Number(sound["m_nChannels"])),
		Duration:   float32(kv3.Number(sound["m_flDuration"])),
	}, uint32(kv3.Number(sound["m_nStreamingSize"])), nil
}

// packedHeader reads the header of an older sound, packed in DATA before its
// loop and stream fields, and the size of its audio.
func packedHeader(blocks []resource.Block, version uint16) (*Sound, uint32, error) {
	// Read the fields every version has.
	header, ok := resource.Find(blocks, "DATA")
	if !ok || len(header) < 32 {
		return nil, 0, errors.New("The sound header is truncated")
	}
	out := &Sound{Duration: math.Float32frombits(binary.LittleEndian.Uint32(header[12:]))}

	// Read the encoding, the sample rate and the channels.
	if version == 4 {
		// Version 4 gives each its own field.
		out.SampleRate = uint32(binary.LittleEndian.Uint16(header))
		out.Channels = uint32(header[3])
		if formats := []string{PCM16, PCM8, MP3, adpcm}; int(header[2]) < len(formats) {
			out.Format = formats[header[2]]
		}
	} else {
		// Earlier ones pack them into the bits of one word.
		info := binary.LittleEndian.Uint32(header)
		out.SampleRate = info >> 14 & 0xffff
		out.Channels = info >> 7 & 3
		switch {
		case info&3 == 2:
			out.Format = MP3
		case info>>12&3 == 2:
			out.Format = adpcm
		case info>>2&31 == 8:
			out.Format = PCM8
		default:
			out.Format = PCM16
		}
	}
	return out, binary.LittleEndian.Uint32(header[28:]), nil
}

// wave returns PCM samples behind a standard WAVE header, in their stored
// encoding.
func wave(sound *Sound, samples []byte) []byte {
	// Measure a sample frame.
	bits := uint16(16)
	if sound.Format == PCM8 {
		bits = 8
	}
	align := uint16(sound.Channels) * bits / 8

	// Write the RIFF container and open the fixed-size PCM format chunk.
	size := uint32(len(samples))
	out := make([]byte, 0, 44+len(samples)+len(samples)%2)
	out = append(out, "RIFF"...)
	out = binary.LittleEndian.AppendUint32(out, 36+size+size%2)
	out = append(out, "WAVEfmt "...)
	out = binary.LittleEndian.AppendUint32(out, 16)
	out = binary.LittleEndian.AppendUint16(out, 1)
	out = binary.LittleEndian.AppendUint16(out, uint16(sound.Channels))

	// Describe each sample frame in the original channel layout.
	out = binary.LittleEndian.AppendUint32(out, sound.SampleRate)
	out = binary.LittleEndian.AppendUint32(out, sound.SampleRate*uint32(align))
	out = binary.LittleEndian.AppendUint16(out, align)
	out = binary.LittleEndian.AppendUint16(out, bits)

	// Append the samples and pad an odd-sized chunk.
	out = append(out, "data"...)
	out = binary.LittleEndian.AppendUint32(out, size)
	out = append(out, samples...)
	if size%2 != 0 {
		out = append(out, 0)
	}
	return out
}
