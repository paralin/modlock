package texture

import (
	"encoding/binary"
	"math"
	"testing"

	"github.com/paralin/modlock/source2/resource"
)

// TestAverageColor keeps the stored linear reflectivity as the shader's pivot.
func TestAverageColor(t *testing.T) {
	// Encode distinct channels before the dimensions in a compiled texture header.
	header := make([]byte, 40)
	average := [3]float32{0.125, 0.375, 0.75}
	for i, value := range average {
		binary.LittleEndian.PutUint32(header[4+i*4:], math.Float32bits(value))
	}
	binary.LittleEndian.PutUint16(header[20:], 4)
	binary.LittleEndian.PutUint16(header[22:], 4)
	header[26], header[27] = byte(FormatRGBA8888), 1
	compiled, err := resource.Write(1, []resource.Block{{Tag: "DATA", Data: header}})
	if err != nil {
		t.Fatal(err)
	}

	// Read the RGB values without gamma correction or overlapping the dimensions.
	read, err := Read(compiled)
	if err != nil {
		t.Fatal(err)
	}
	if read.AverageColor != average || read.Width != 4 || read.Height != 4 {
		t.Fatalf("texture header = %+v; want average %v and 4x4", read, average)
	}
}

// TestMipSizeLayers checks that a volume halves its slices with each mip while
// an array of cubes keeps every texture and face.
func TestMipSizeLayers(t *testing.T) {
	texture := &Texture{Width: 8, Height: 8, Depth: 4, Format: FormatBGRA8888, Mips: 2}
	for flags, want := range map[int]int{FlagVolume: 4 * 4 * 4 * 2, FlagCube: 4 * 4 * 4 * 4 * 6, 0: 4 * 4 * 4 * 4} {
		texture.Flags = flags
		if got, ok := texture.MipSize(1); !ok || got != want {
			t.Errorf("flags %#x: got %d bytes, want %d", flags, got, want)
		}
	}
}
