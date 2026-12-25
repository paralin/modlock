package assets

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"strings"
	"testing"

	"github.com/paralin/modlock/source2/texture"
)

// TestTextureWritesItsImage describes a compiled texture and writes its image
// beside the person, or where they ask.
func TestTextureWritesItsImage(t *testing.T) {
	// Compile a picture with one red pixel.
	useProject(t, nil)
	picture := image.NewNRGBA(image.Rect(0, 0, 4, 2))
	red := color.NRGBA{R: 255, A: 255}
	picture.SetNRGBA(1, 1, red)
	compiled, err := texture.WritePNG(picture)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeFile("images/icon_png.vtex_c", compiled); err != nil {
		t.Fatal(err)
	}

	// Write it to its own name and to another.
	text := printed(t, "texture", "images/icon_png.vtex_c")
	if !strings.Contains(text, " 4x2, 1 mips\n") || !strings.HasSuffix(text, "wrote icon_png.png\n") {
		t.Errorf("texture printed %q", text)
	}
	printed(t, "texture", "--output", "art/icon.png", "images/icon_png.vtex_c")
	for _, name := range []string{"icon_png.png", "art/icon.png"} {
		file, err := os.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := png.Decode(file)
		_ = file.Close()
		if err != nil || color.NRGBAModel.Convert(decoded.At(1, 1)) != red {
			t.Errorf("%s holds the wrong picture: %v", name, err)
		}
	}
}

// TestTextureRefusals fails on what is no texture, and writes nothing.
func TestTextureRefusals(t *testing.T) {
	useProject(t, map[string]string{"a.vtex_c": "bad"})
	refused(t, "name one file", "texture")
	refused(t, "truncated", "texture", "a.vtex_c")
	if _, err := os.Stat("a.png"); !os.IsNotExist(err) {
		t.Errorf("a file that is no texture left a.png: %v", err)
	}
}
