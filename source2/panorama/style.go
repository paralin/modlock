package panorama

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"strings"

	"github.com/paralin/modlock/source2/kv3"
	"github.com/paralin/modlock/source2/resource"
	"github.com/pkg/errors"
)

// style compiles a style sheet to its .vcss_c resource: the minified text
// with each url() rewritten to the compiled resource the game loads, a table
// of the images it names, and a source map from the text back to the sheet's
// lines. read returns a compiled resource by its path, such as
// panorama/images/x_png.vtex_c, from the mod's files or the game's; nil reads
// none.
func style(addon, file string, source []byte, read func(name string) ([]byte, error)) ([]byte, error) {
	// Minify the sheet, collecting the images it names.
	sheet, err := minify(source)
	if err != nil {
		return nil, errors.Wrap(err, file)
	}

	// The data block holds the source's checksum, then the table of images,
	// then the text.
	crc := crc32.ChecksumIEEE(source)
	data := binary.LittleEndian.AppendUint32(nil, crc)
	data = append(data, imageTable(sheet.images, read)...)
	data = append(data, sheet.text...)
	sourceMap, err := sheet.sourceMap()
	if err != nil {
		return nil, err
	}

	// The edit record names the sheet's source and compiled resource.
	red2, err := editInfo([]kv3.Object{
		dependency(addon, file, crc, true),
		dependency(addon, strings.TrimSuffix(file, ".css")+".vcss", 0, false),
	}, "CompilePanorama", "Panorama Style Compiler Version", 11)
	if err != nil {
		return nil, err
	}
	return resource.Write(3, []resource.Block{{Tag: "RED2", Data: red2}, {Tag: "DATA", Data: data}, {Tag: "SrMa", Data: sourceMap}})
}

// imageTable returns the count of a sheet's images and an entry for each. An
// image read cannot find or parse, such as a stock image when no game is
// installed, gets no entry: the game then sizes it from the texture when it
// loads, as it does an image a Modlock layout names. A guessed entry would be
// worse, since the game keeps the first size a sheet gives an image for every
// panel that draws it.
func imageTable(images []string, read func(name string) ([]byte, error)) []byte {
	// Write an entry for each image read finds.
	var entries []byte
	var count uint16
	for _, name := range images {
		entry, ok := findImage(read, name)
		if !ok {
			continue
		}
		entries = append(append(entries, name...), 0)
		entries = binary.LittleEndian.AppendUint16(entries, entry.width)
		entries = binary.LittleEndian.AppendUint16(entries, entry.height)
		entries = binary.LittleEndian.AppendUint32(entries, entry.crc)
		count++
	}

	// Their count goes first.
	return append(binary.LittleEndian.AppendUint16(nil, count), entries...)
}

// sheetText returns the text of a compiled sheet's data block, after the
// checksum and the table of images.
func sheetText(data []byte) ([]byte, error) {
	// Read the count of images.
	if len(data) < 6 {
		return nil, errors.New("The style sheet's data block is too short")
	}
	at := 6

	// Skip each image's name, its zero, its two sizes and its checksum.
	for range binary.LittleEndian.Uint16(data[4:]) {
		end := bytes.IndexByte(data[at:], 0)
		if end < 0 || at+end+9 > len(data) {
			return nil, errors.New("The style sheet's image table is cut short")
		}
		at += end + 9
	}
	return data[at:], nil
}

// maxIndent bounds how far DecompileStyle indents, so a sheet's text grows in
// proportion to the sheet however deeply it nests.
const maxIndent = 16

// DecompileStyle prints a compiled .vcss_c style sheet with one declaration
// per line, which Compile builds back to the same text.
func DecompileStyle(compiled []byte) (string, error) {
	// Read the sheet's text.
	data, err := resource.ReadBlock(compiled, "DATA")
	if err != nil {
		return "", err
	}
	text, err := sheetText(data)
	if err != nil {
		return "", err
	}

	// Indent the first character of each line.
	var out strings.Builder
	depth, line := 0, true
	indent := func() {
		if line {
			out.WriteString(strings.Repeat("\t", min(depth, maxIndent)))
			line = false
		}
	}

	// Break the text after each brace and semicolon outside strings.
	for i := 0; i < len(text); i++ {
		switch c := text[i]; c {
		case '"', '\'':
			end := i + 1 + bytes.IndexByte(text[i+1:], c)
			if end == i {
				end = len(text) - 1
			}
			indent()
			out.Write(text[i : end+1])
			i = end
		case '{':
			out.WriteString("\n")
			line = true
			indent()
			out.WriteString("{\n")
			depth++
			line = true
		case ';':
			out.WriteString(";\n")
			line = true
		case '}':
			depth = max(depth-1, 0)
			line = true
			indent()
			out.WriteString("}\n")
			if depth == 0 {
				out.WriteString("\n")
			}
			line = true
		default:
			indent()
			out.WriteByte(c)
		}
	}
	return out.String(), nil
}
