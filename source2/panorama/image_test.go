package panorama

import (
	"bytes"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"io/fs"
	"reflect"
	"testing"
	"testing/fstest"

	"github.com/paralin/modlock/source2/resource"
	"github.com/paralin/modlock/source2/texture"
)

// TestCompileImages compiles an addon's own images from source, and a sheet
// that names them records each image's size and source checksum.
func TestCompileImages(t *testing.T) {
	// Draw a palette PNG, which the texture must hold as RGBA.
	drawn := image.NewPaletted(image.Rect(0, 0, 6, 4), color.Palette{color.NRGBA{}, color.NRGBA{200, 120, 40, 128}})
	drawn.SetColorIndex(5, 3, 1)
	var mark bytes.Buffer
	if err := png.Encode(&mark, drawn); err != nil {
		t.Fatal(err)
	}
	vector := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"><path d="M0 0L8 8"/></svg>`)

	// Compile them beside a sheet that sorts before them in the walk.
	tree, err := CompileTree("mymod", fstest.MapFS{
		"panorama/images/mymod/mark.png": {Data: mark.Bytes()},
		"panorama/images/mymod/star.svg": {Data: vector},
		"panorama/a.css": {Data: []byte(
			`.A { background-image: url("file://{images}/mymod/mark.png"); } .B { background-image: url("file://{images}/mymod/star.svg"); }`)},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}

	// The texture decodes to the drawn image, and the vector keeps its text.
	raster := tree["panorama/images/mymod/mark_png.vtex_c"]
	if raster == nil {
		t.Fatalf("the tree holds no texture: %v", tree)
	}
	read, err := texture.Read(raster.Data)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := read.Image()
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Rect != drawn.Rect || decoded.NRGBAAt(5, 3) != (color.NRGBA{200, 120, 40, 128}) || decoded.NRGBAAt(0, 0) != (color.NRGBA{}) {
		t.Fatalf("the texture decodes to %v with %v at its corner", decoded.Rect, decoded.NRGBAAt(5, 3))
	}
	star := tree["panorama/images/mymod/star.vsvg_c"]
	if star == nil {
		t.Fatalf("the tree holds no vector image: %v", tree)
	}
	if text, err := DecompileFile("star.vsvg_c", star.Data); err != nil || !bytes.Equal(text, vector) {
		t.Fatalf("the vector image holds %q, %v", text, err)
	}

	// The sheet's table holds the entries the game's own compiler would write.
	want := []imageEntry{{6, 4, crc32.ChecksumIEEE(mark.Bytes())}, {0, 0, crc32.ChecksumIEEE(vector)}}
	var got []imageEntry
	for _, name := range []string{"panorama/images/mymod/mark_png.vtex", "panorama/images/mymod/star.vsvg"} {
		entry, ok := findImage(func(name string) ([]byte, error) { return fs.ReadFile(tree, name) }, name)
		if !ok {
			t.Fatalf("%s has no entry", name)
		}
		got = append(got, entry)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("the images' entries are %v, want %v", got, want)
	}
	if table := styleTable(t, tree["panorama/a.vcss_c"].Data); len(table) != 2 {
		t.Fatalf("the sheet records %v, want both images", table)
	}
}

// TestCompileImageErrors refuses an image the game would draw as nothing.
func TestCompileImageErrors(t *testing.T) {
	for name, source := range map[string]string{
		"panorama/images/a.png": "not a png",
		"panorama/images/a.svg": "<svg><path></svg>",
		"panorama/images/b.svg": "<html></html>",
	} {
		if _, err := Compile("mymod", name, []byte(source), nil); err == nil {
			t.Errorf("%s compiled from %q", name, source)
		}
	}
}

// TestVectorData compiles a vector image to the block the game's compiler
// writes: the text's CRC-32, two zero bytes and the text. A block without
// that header still gives its text.
func TestVectorData(t *testing.T) {
	// The expected checksum is written out, not computed by the code.
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`)
	compiled, err := Compile("mymod", "panorama/images/mymod/empty.svg", svg, nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := resource.ReadBlock(compiled, "DATA")
	if err != nil {
		t.Fatal(err)
	}
	if want := append([]byte{0xc4, 0xf7, 0x91, 0x93, 0, 0}, svg...); !bytes.Equal(data, want) {
		t.Fatalf("DATA is %q, not %q", data, want)
	}

	// Both forms of the block hold the same text.
	for _, block := range [][]byte{data, svg} {
		if got := VectorSource(block); !bytes.Equal(got, svg) {
			t.Fatalf("VectorSource returns %q for %q", got, block)
		}
	}
}
