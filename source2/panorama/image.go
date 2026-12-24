package panorama

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"image"
	"image/draw"
	"image/png"
	"io"
	"strings"

	"github.com/paralin/modlock/source2/kv3"
	"github.com/paralin/modlock/source2/resource"
	"github.com/paralin/modlock/source2/texture"
	"github.com/pkg/errors"
)

// imageEntry is what a style sheet records about an image it names. The game
// takes the size as the image's own wherever the image is drawn, the game's
// own panels included, when the sheet is the first to name it, so an entry
// with the wrong size hides the image everywhere until the game restarts.
type imageEntry struct {
	// width is the image's width, or zero for a vector image.
	width uint16
	// height is the image's height, or zero for a vector image.
	height uint16
	// crc is the checksum of the image's source file.
	crc uint32
}

// isImage reports whether a compiled resource name, such as
// panorama/images/x_png.vtex, is an image a sheet's table lists.
func isImage(name string) bool {
	return strings.HasSuffix(name, ".vtex") || strings.HasSuffix(name, ".vsvg")
}

// describeImage reads the entry for the image name from its compiled resource:
// a texture's size from its header, and the checksum its edit record gives its
// source file. Valve's compiler writes the same entry for every image the
// game's own sheets name.
func describeImage(name string, compiled []byte) (imageEntry, error) {
	// A texture's data block opens with its version, flags and four floats
	// of reflectivity, then its width and height.
	blocks, err := resource.Read(compiled)
	if err != nil {
		return imageEntry{}, err
	}
	var entry imageEntry
	if strings.HasSuffix(name, ".vtex") {
		data, _ := resource.Find(blocks, "DATA")
		if len(data) < 24 || binary.LittleEndian.Uint16(data) != 1 {
			return imageEntry{}, errors.Errorf("%s has no texture header this compiler reads", name)
		}
		entry.width, entry.height = binary.LittleEndian.Uint16(data[20:]), binary.LittleEndian.Uint16(data[22:])
	}

	// The source is the first input the edit record lists as present: a
	// vector image's .svg, or the .png a texture was built from.
	red2, ok := resource.Find(blocks, "RED2")
	if !ok {
		return imageEntry{}, errors.Errorf("%s has no edit record", name)
	}
	decoded, err := kv3.Decode(red2)
	if err != nil {
		return imageEntry{}, errors.Wrap(err, name)
	}
	record, _ := decoded.(map[string]any)
	for _, key := range []string{"m_InputDependencies", "m_AdditionalInputDependencies"} {
		for _, item := range kv3.List(record[key]) {
			if source, _ := item.(map[string]any); source["m_bFileExists"] == true {
				entry.crc = uint32(int64(kv3.Number(source["m_nFileCRC"])))
				return entry, nil
			}
		}
	}
	return imageEntry{}, errors.Errorf("%s names no source file", name)
}

// vectorImage compiles an SVG to its .vsvg_c resource, which stores the text.
func vectorImage(in input) ([]byte, error) {
	// The game draws nothing for a malformed image, so refuse one here.
	if err := checkSVG(in.data); err != nil {
		return nil, errors.Wrap(err, in.file)
	}
	return vectorCompiler.write([]any{in.present()}, resource.Block{Tag: "DATA", Data: in.data})
}

// checkSVG reports source that is not well-formed XML with an svg root.
func checkSVG(source []byte) error {
	// Read every token, so an error anywhere counts.
	decoder := xml.NewDecoder(bytes.NewReader(source))
	root := ""
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if start, ok := token.(xml.StartElement); ok && root == "" {
			root = start.Name.Local
		}
	}

	// Check what the first element was.
	if root != "svg" {
		return errors.New("The image has no svg element at its root")
	}
	return nil
}

// rasterImage compiles a PNG to its .vtex_c resource: a texture whose one mip
// is the image as an 8-bit RGBA PNG, which the game decodes when it loads the
// texture.
func rasterImage(in input) ([]byte, error) {
	// Decode the image, so a damaged one names its error.
	decoded, err := png.Decode(bytes.NewReader(in.data))
	if err != nil {
		return nil, errors.Wrap(err, in.file)
	}
	img := image.NewNRGBA(image.Rect(0, 0, decoded.Bounds().Dx(), decoded.Bounds().Dy()))
	draw.Draw(img, img.Rect, decoded, decoded.Bounds().Min, draw.Src)

	// Write the texture beside the record of its source.
	record, err := imageCompiler.record([]any{in.present()})
	if err != nil {
		return nil, err
	}
	compiled, err := texture.WritePNG(img, record)
	return compiled, errors.Wrap(err, in.file)
}
