package studio

import (
	"bytes"
	"encoding/binary"
	"math"
	"net/http"
	"time"

	"github.com/paralin/modlock/source2/resource"
	"github.com/pkg/errors"
)

// readSound reads the sound header and its appended audio, without transcoding.
// The container's declared size excludes streaming audio, unlike its blocks.
func readSound(data []byte) (*Sound, []byte, error) {
	// Read the header, which gives the size of the trailing audio.
	blocks, err := resource.Read(data)
	if err != nil {
		return nil, nil, err
	}
	out, size, err := soundHeader(blocks, binary.LittleEndian.Uint16(data[6:]))
	if err != nil || out.Unavailable != "" {
		return out, nil, err
	}

	// Unsupported encodings remain inspectable without offering dead controls.
	if out.Format != "MP3" && out.Format != "PCM8" && out.Format != "PCM16" {
		out.Unavailable = "This sound's encoding cannot be previewed. Choose another sound."
		return out, nil, nil
	}

	// Find the audio, which a browser plays as it is when it is MP3.
	start := uint64(binary.LittleEndian.Uint32(data))
	if size == 0 || start > uint64(len(data)) || uint64(size) > uint64(len(data))-start {
		return nil, nil, errors.New("The sound's audio is missing or truncated")
	}
	audio := data[int(start) : int(start)+int(size)]
	if out.Format == "MP3" {
		return out, audio, nil
	}
	if out.SampleRate == 0 || out.Channels == 0 || out.Channels > 8 {
		return nil, nil, errors.New("The sound has an invalid sample rate or channel count")
	}
	return out, wave(out, audio), nil
}

// packedFormats are the encodings a version 4 header numbers.
var packedFormats = [...]string{"PCM16", "PCM8", "MP3", "ADPCM"}

// soundHeader describes the sound of a resource of version, and returns the
// size of its audio.
func soundHeader(blocks []resource.Block, version uint16) (*Sound, uint32, error) {
	// Version 5 stores voice-container metadata in CTRL instead of DATA.
	if version >= 5 {
		ctrl, err := decodeTag(blocks, "CTRL")
		if err != nil {
			return nil, 0, err
		}
		sound := ctrl.object("m_vSound")
		if sound == nil {
			return &Sound{Unavailable: "This sound combines other sounds. Choose a sound file to preview."}, 0, nil
		}
		return &Sound{
			Format:     sound.text("m_nFormat"),
			SampleRate: uint32(sound.number("m_nRate")),
			Channels:   uint32(sound.number("m_nChannels")),
			Duration:   float32(sound.number("m_flDuration")),
		}, uint32(sound.number("m_nStreamingSize")), nil
	}

	// Older resources keep a packed header followed by loop and stream fields.
	header, ok := resource.Find(blocks, "DATA")
	if !ok || len(header) < 32 {
		return nil, 0, errors.New("The sound header is truncated")
	}
	out := &Sound{Duration: math.Float32frombits(binary.LittleEndian.Uint32(header[12:]))}
	size := binary.LittleEndian.Uint32(header[28:])
	if version == 4 {
		out.SampleRate = uint32(binary.LittleEndian.Uint16(header))
		out.Channels = uint32(header[3])
		if format := int(header[2]); format < len(packedFormats) {
			out.Format = packedFormats[format]
		}
		return out, size, nil
	}

	// Before version 4, one word packs them as bit fields.
	info := binary.LittleEndian.Uint32(header)
	out.SampleRate = info >> 14 & 0xffff
	out.Channels = info >> 7 & 3
	switch {
	case info&3 == 2:
		out.Format = "MP3"
	case info>>12&3 == 2:
		out.Format = "ADPCM"
	case info>>2&31 == 8:
		out.Format = "PCM8"
	default:
		out.Format = "PCM16"
	}
	return out, size, nil
}

// wave returns sound's samples behind a standard PCM WAVE header, in their
// stored encoding.
func wave(sound *Sound, samples []byte) []byte {
	// Size each sample frame in the original channel layout.
	bits := uint16(16)
	if sound.Format == "PCM8" {
		bits = 8
	}
	align := uint16(sound.Channels) * bits / 8
	size := uint32(len(samples))

	// Write the RIFF container and fixed-size PCM format chunk.
	le := binary.LittleEndian
	out := make([]byte, 0, 44+len(samples)+len(samples)%2)
	out = le.AppendUint32(append(out, "RIFF"...), 36+size+size%2)
	out = le.AppendUint32(append(out, "WAVEfmt "...), 16)
	out = le.AppendUint16(out, 1)
	out = le.AppendUint16(out, uint16(sound.Channels))
	out = le.AppendUint32(out, sound.SampleRate)
	out = le.AppendUint32(out, sound.SampleRate*uint32(align))

	// Append the stored samples and pad an odd-sized chunk.
	out = le.AppendUint16(out, align)
	out = le.AppendUint16(out, bits)
	out = le.AppendUint32(append(out, "data"...), size)
	out = append(out, samples...)
	if size%2 != 0 {
		out = append(out, 0)
	}
	return out
}

// sound answers metadata or browser-playable audio for one local archive sound.
func (a *Assets) sound(w http.ResponseWriter, r *http.Request) error {
	// Read only the selected archive entry; sounds are never cached on disk.
	data, err := a.readFile(r.PathValue("name"))
	if err != nil {
		return err
	}
	sound, audio, err := readSound(data)
	if err != nil {
		return fail(http.StatusUnprocessableEntity, err)
	}
	if r.URL.Query().Get("audio") != "1" {
		return writeMessage(w, sound)
	}
	if sound.Unavailable != "" {
		return fail(http.StatusUnprocessableEntity, errors.New(sound.Unavailable))
	}

	// ServeContent handles byte ranges used by the browser to seek and resume.
	mime, extension := "audio/wav", ".wav"
	if sound.Format == "MP3" {
		mime, extension = "audio/mpeg", ".mp3"
	}
	w.Header().Set("Content-Type", mime)
	http.ServeContent(w, r, "sound"+extension, time.Time{}, bytes.NewReader(audio))
	return nil
}
