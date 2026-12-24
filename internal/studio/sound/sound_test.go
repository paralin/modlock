package sound

import (
	"encoding/binary"
	"math"
	"testing"

	"github.com/paralin/modlock/source2/resource"
)

// TestSoundPlayback checks compiled headers, intact audio and truncated payloads.
func TestSoundPlayback(t *testing.T) {
	for _, encoding := range []byte{0, 1, 2, 3} {
		header := make([]byte, 48)
		binary.LittleEndian.PutUint16(header, 44100)
		header[2], header[3] = encoding, 2
		binary.LittleEndian.PutUint32(header[12:], math.Float32bits(1.25))
		binary.LittleEndian.PutUint32(header[28:], 4)
		data, err := resource.Write(4, []resource.Block{{Tag: "DATA", Data: header}})
		if err != nil {
			t.Fatal(err)
		}
		data = append(data, 1, 2, 3, 4)
		desc, audio, err := Read(data)
		if err != nil {
			t.Fatal(err)
		}
		if desc.SampleRate != 44100 || desc.Channels != 2 || desc.Duration != 1.25 {
			t.Fatalf("metadata: %+v", desc)
		}
		switch encoding {
		case 0, 1:
			if string(audio[:4]) != "RIFF" || binary.LittleEndian.Uint32(audio[40:]) != 4 || string(audio[44:]) != "\x01\x02\x03\x04" {
				t.Fatalf("bad WAVE: %x", audio)
			}
		case 2:
			if string(audio) != "\x01\x02\x03\x04" {
				t.Fatalf("changed MP3: %x", audio)
			}
		case 3:
			if desc.Unavailable == "" || len(audio) != 0 {
				t.Fatal("ADPCM offered for playback")
			}
		}
		if encoding != 3 {
			if _, _, err := Read(data[:len(data)-1]); err == nil {
				t.Fatal("accepted truncated audio")
			}
		}
	}
}
