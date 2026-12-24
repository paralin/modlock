package preview

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
	"testing/fstest"
	"unicode/utf16"
)

// TestFontFacesNameTheGameFamilies checks the page's faces take their family,
// weight and style from each face file's tables, that a family fonts.conf
// replaces in English draws only with its replacement's faces, and that a
// family with spaces is found without them too, as Panorama finds it.
func TestFontFacesNameTheGameFamilies(t *testing.T) {
	dir := fstest.MapFS{
		"retaildemo-semibolditalic.otf": {Data: openType("Retail Demo Semibold", "Retail Demo", 600, true)},
		"radiance-regular.otf":          {Data: openType("Radiance", "", 400, false)},
		"valvepulp-bold.ttf":            {Data: openType("VALVE Pulp", "", 700, false)},
		"readme.txt":                    {Data: []byte("not a face")},
		"fonts.conf": {Data: []byte(`<?xml version='1.0'?>
<!DOCTYPE fontconfig SYSTEM 'fonts.dtd'>
<fontconfig>
	<match>
		<test name="family"><string>Radiance</string></test>
		<test name="lang"><string>en-us</string></test>
		<edit name="family" mode="assign" binding="strong"><string>Retail Demo</string></edit>
	</match>
	<match>
		<test name="family"><string>Radiance</string></test>
		<test name="lang"><string>ja-jp</string></test>
		<edit name="family" mode="assign" binding="strong"><string>Noto Sans JP</string></edit>
	</match>
</fontconfig>`)},
	}
	css := string(fontFaces(dir))
	for _, want := range []string{
		`@font-face { font-family: "VALVEPulp"; src: url("valvepulp-bold.ttf"); font-weight: 700; font-style: normal; }`,
		`@font-face { font-family: "Retail Demo"; src: url("retaildemo-semibolditalic.otf"); font-weight: 600; font-style: italic; }`,
		`@font-face { font-family: "Radiance"; src: url("retaildemo-semibolditalic.otf"); font-weight: 600; font-style: italic; }`,
	} {
		if !strings.Contains(css, want) {
			t.Errorf("missing %s in\n%s", want, css)
		}
	}
	if strings.Contains(css, "readme") || strings.Contains(css, "radiance-regular") || strings.Contains(css, "Noto Sans JP") {
		t.Errorf("unexpected face in\n%s", css)
	}
}

// openType returns a face file holding only a name table, with family and,
// when set, a typographic family, and an OS/2 table with weight and italic.
func openType(family, typographic string, weight uint16, italic bool) []byte {
	// Build the name table with Windows Unicode US English records.
	var names, strs bytes.Buffer
	type record struct {
		id   uint16
		text string
	}
	records := []record{{1, family}}
	if typographic != "" {
		records = append(records, record{16, typographic})
	}
	put := func(buf *bytes.Buffer, values ...uint16) {
		for _, value := range values {
			_ = binary.Write(buf, binary.BigEndian, value)
		}
	}
	put(&names, 0, uint16(len(records)), uint16(6+12*len(records)))
	for _, each := range records {
		text := utf16.Encode([]rune(each.text))
		put(&names, 3, 1, 0x409, each.id, uint16(2*len(text)), uint16(strs.Len()))
		put(&strs, text...)
	}
	names.Write(strs.Bytes())

	// Build OS/2 with the weight and fsSelection.
	os2 := make([]byte, 78)
	binary.BigEndian.PutUint16(os2[4:], weight)
	if italic {
		binary.BigEndian.PutUint16(os2[62:], 1)
	}

	// Lay out the header, the table directory and the two tables.
	var font bytes.Buffer
	font.Write([]byte("OTTO"))
	put(&font, 2, 0, 0, 0)
	offset := uint32(12 + 2*16)
	for _, table := range []struct {
		tag  string
		data []byte
	}{{"OS/2", os2}, {"name", names.Bytes()}} {
		font.WriteString(table.tag)
		_ = binary.Write(&font, binary.BigEndian, []uint32{0, offset, uint32(len(table.data))})
		offset += uint32(len(table.data))
	}
	font.Write(os2)
	font.Write(names.Bytes())
	return font.Bytes()
}
