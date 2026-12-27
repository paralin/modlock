package texture

import (
	"encoding/binary"
	"image"
	"image/color"
	"testing"

	"github.com/paralin/modlock/source2/kv3"
	"github.com/paralin/modlock/source2/resource"
)

// madeWith encodes the compiler's record of a texture with these special
// dependencies.
func madeWith(t *testing.T, names ...string) resource.Block {
	t.Helper()
	var dependencies []any
	for _, name := range names {
		dependencies = append(dependencies, kv3.Object{
			{Key: "m_CompilerIdentifier", Value: "CompileTexture"},
			{Key: "m_String", Value: name},
		})
	}
	data, err := kv3.Encode(kv3.Object{{Key: "m_SpecialDependencies", Value: dependencies}})
	if err != nil {
		t.Fatal(err)
	}
	return resource.Block{Tag: "RED2", Data: data}
}

// decoded compiles a 4x4 DXT5 texture of one stored color, with the given
// 5-bit blue, and returns the color it decodes to.
func decoded(t *testing.T, blue uint16, record ...resource.Block) color.NRGBA {
	t.Helper()
	// The one block has alpha 100, red 181 and green 113 in every texel.
	header := make([]byte, 40)
	binary.LittleEndian.PutUint16(header[20:], 4)
	binary.LittleEndian.PutUint16(header[22:], 4)
	header[26], header[27] = byte(FormatDXT5), 1
	block := make([]byte, 16)
	block[0], block[1] = 100, 100
	stored := 22<<11 | 28<<5 | blue
	binary.LittleEndian.PutUint16(block[8:], stored)
	binary.LittleEndian.PutUint16(block[10:], stored)
	compiled, err := resource.Write(1, append(record, resource.Block{Tag: "DATA", Data: header}))
	if err != nil {
		t.Fatal(err)
	}

	// Decode it, and check that the block is one color.
	read, err := Read(append(compiled, block...))
	if err != nil {
		t.Fatal(err)
	}
	img, err := read.Image()
	if err != nil {
		t.Fatal(err)
	}
	first := img.NRGBAAt(0, 0)
	if last := img.NRGBAAt(3, 3); last != first {
		t.Fatalf("the block decoded to %v and %v", first, last)
	}
	return first
}

// TestYCoCg checks that a DXT5 texture decodes to its colors when the
// compiler's record says it holds YCoCg, and as stored when it does not.
func TestYCoCg(t *testing.T) {
	version := "Texture Compiler Version"
	converted := madeWith(t, version, ycocgConversion)
	for name, test := range map[string]struct {
		blue   uint16
		record []resource.Block
		want   color.NRGBA
	}{
		"unscaled":         {0, []resource.Block{converted}, color.NRGBA{168, 85, 62, 255}},
		"scaled by four":   {3, []resource.Block{converted}, color.NRGBA{117, 96, 91, 255}},
		"plain colors":     {3, []resource.Block{madeWith(t, version)}, color.NRGBA{181, 113, 24, 100}},
		"without a record": {3, nil, color.NRGBA{181, 113, 24, 100}},
	} {
		if got := decoded(t, test.blue, test.record...); got != test.want {
			t.Errorf("%s: got %v, want %v", name, got, test.want)
		}
	}
}

// TestYCoCgPNG checks that a texture stored as a PNG keeps its colors, though
// its record lists the conversion that the game does when it loads it.
func TestYCoCgPNG(t *testing.T) {
	want := color.NRGBA{181, 113, 24, 100}
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	img.SetNRGBA(0, 0, want)
	compiled, err := WritePNG(img, madeWith(t, ycocgConversion))
	if err != nil {
		t.Fatal(err)
	}
	read, err := Read(compiled)
	if err != nil {
		t.Fatal(err)
	}
	read.Format = FormatPNGDXT5
	if read.YCoCg() {
		t.Error("a PNG reports YCoCg blocks")
	}
	stored, err := read.Image()
	if err != nil {
		t.Fatal(err)
	}
	if got := stored.NRGBAAt(0, 0); got != want {
		t.Errorf("got %v, want %v", got, want)
	}
}
