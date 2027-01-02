package preview

import (
	"bytes"
	"encoding/binary"
	"math"
	"strings"
	"testing"
	"testing/fstest"
	"unicode/utf16"
)

// TestFontFacesNameTheGameFamilies checks the page's faces take their family,
// weight and style from each face file's tables, that a family fonts.conf
// replaces in English draws only with its replacement's faces, that the first of
// two faces alike is the one drawn, and that a
// family with spaces is found without them too, as Panorama finds it.
func TestFontFacesNameTheGameFamilies(t *testing.T) {
	dir := fstest.MapFS{
		"retaildemo-semibolditalic.otf": {Data: openType("Retail Demo Semibold", "Retail Demo", 600, true, "")},
		"radiance-regular.otf":          {Data: openType("Radiance", "", 400, false, "")},
		"valvepulp-bold.ttf":            {Data: openType("VALVE Pulp", "", 700, false, "")},
		"valvepulpthai-bold.ttf":        {Data: openType("VALVE Pulp", "", 700, false, "")},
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
	if strings.Contains(css, "readme") || strings.Contains(css, "thai") || strings.Contains(css, "radiance-regular") || strings.Contains(css, "Noto Sans JP") {
		t.Errorf("unexpected face in\n%s", css)
	}
}

// TestNotoFillsTheGaps checks a character the replacement face lacks draws in
// the nearest weight of Noto Sans JP, as in the game.
func TestNotoFillsTheGaps(t *testing.T) {
	faces := fstest.MapFS{
		"retaildemo-medium.otf":  {Data: openType("Retail Demo", "", 500, false, "09AZ")},
		"radiance-medium.otf":    {Data: openType("Radiance", "", 500, false, "!~")},
		"notosansjp-regular.ttf": {Data: openType("Noto Sans JP", "", 400, false, "!~")},
		"notosansjp-bold.ttf":    {Data: openType("Noto Sans JP", "", 700, false, "!~")},
		"fonts.conf": {Data: []byte(`<fontconfig><match>
	<test name="family"><string>Radiance</string></test>
	<test name="lang"><string>en-us</string></test>
	<edit name="family" mode="assign"><string>Retail Demo</string></edit>
</match></fontconfig>`)},
	}

	// The browser reads the last rule first, so the one that fills the gaps
	// comes before it, at the replacement's weight.
	want := `@font-face { font-family: "Radiance"; src: url("notosansjp-regular.ttf"); font-weight: 500; font-style: normal; }
@font-face { font-family: "Radiance"; src: url("retaildemo-medium.otf"); font-weight: 500; font-style: normal; unicode-range: U+30-39, U+41-5A; }
`
	if css := string(fontFaces(faces)); !strings.HasSuffix(css, want) {
		t.Errorf("faces are\n%s\nwant them to end\n%s", css, want)
	}
}

// TestFaceLineFollowsTheGame checks a face's line against the height the game
// gives it, for the metrics of Retail Demo, VALVE Pulp, which asks for its
// typographic ones, and Black Han Sans, which has a line gap.
func TestFaceLineFollowsTheGame(t *testing.T) {
	for name, test := range map[string]struct {
		selection                                      uint16
		typoAscent, typoDescent, winAscent, winDescent int16
		gap                                            int16
		ascent, descent                                float64
	}{
		"Retail Demo":    {0, 750, -250, 1023, 304, 0, 1.023, 0.304},
		"VALVE Pulp":     {1 << 7, 900, -200, 900, 200, 200, 0.9, 0.3},
		"Black Han Sans": {0, 790, -210, 953, 75, 250, 0.953, 0.325},
	} {
		// Lay the metrics out as the tables hold them.
		os2, head, hhea := make([]byte, 78), make([]byte, 54), make([]byte, 36)
		binary.BigEndian.PutUint16(os2[62:], test.selection)
		binary.BigEndian.PutUint16(os2[68:], uint16(test.typoAscent))
		binary.BigEndian.PutUint16(os2[70:], uint16(test.typoDescent))
		binary.BigEndian.PutUint16(os2[74:], uint16(test.winAscent))
		binary.BigEndian.PutUint16(os2[76:], uint16(test.winDescent))
		binary.BigEndian.PutUint16(head[18:], 1000)
		binary.BigEndian.PutUint16(hhea[8:], uint16(test.gap))
		ascent, descent := faceLine(os2, head, hhea)
		if math.Abs(ascent-test.ascent) > 1e-9 || math.Abs(descent-test.descent) > 1e-9 {
			t.Errorf("%s reaches %g above and %g below, want %g and %g", name, ascent, descent, test.ascent, test.descent)
		}
	}

	// A face without the tables keeps the browser's own line.
	if ascent, descent := faceLine(nil, nil, nil); ascent != 0 || descent != 0 {
		t.Errorf("no tables reach %g above and %g below", ascent, descent)
	}
}

// openType returns a face file holding only a name table, with family and,
// when set, a typographic family, an OS/2 table with weight and italic and,
// when draws is set, a cmap of the ranges its pairs of characters bound.
func openType(family, typographic string, weight uint16, italic bool, draws string) []byte {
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

	// Build a segment mapping of the ranges, which 0xFFFF ends.
	var cmap bytes.Buffer
	if draws != "" {
		var first, last []uint16
		for i := 0; i < len(draws); i += 2 {
			first = append(first, uint16(draws[i]))
			last = append(last, uint16(draws[i+1]))
		}
		first, last = append(first, 0xFFFF), append(last, 0xFFFF)
		size := uint16(2 * len(first))
		put(&cmap, 0, 1, 3, 1, 0, 12)
		put(&cmap, 4, 16+4*size, 0, size, 0, 0, 0)
		put(&cmap, last...)
		put(&cmap, 0)
		put(&cmap, first...)
		put(&cmap, make([]uint16, 2*len(first))...)
	}

	// Lay out the header, the table directory and the tables.
	type table struct {
		tag  string
		data []byte
	}
	tables := []table{{"OS/2", os2}, {"name", names.Bytes()}}
	if cmap.Len() > 0 {
		tables = append(tables, table{"cmap", cmap.Bytes()})
	}
	var font bytes.Buffer
	font.WriteString("OTTO")
	put(&font, uint16(len(tables)), 0, 0, 0)
	offset := uint32(12 + 16*len(tables))
	for _, each := range tables {
		font.WriteString(each.tag)
		_ = binary.Write(&font, binary.BigEndian, []uint32{0, offset, uint32(len(each.data))})
		offset += uint32(len(each.data))
	}
	for _, each := range tables {
		font.Write(each.data)
	}
	return font.Bytes()
}
