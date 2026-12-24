package preview

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode/utf16"

	"github.com/paralin/modlock/session"
)

// fontsDir is where a Deadlock install keeps the faces Panorama draws text
// with, beside the fonts.conf that maps the families the style sheets name
// to the faces each language uses.
const fontsDir = "game/citadel/panorama/fonts"

// fonts serves the game's own faces from the local install to the page, so
// text measures and wraps as it does in the game, or, without an install,
// stand-in faces whose metrics match the game's. The faces stay on this
// computer: the page reads them from the install and nothing copies them.
type fonts struct {
	// dir is the install's font directory, or nil without an install.
	dir fs.FS
	// css returns the page's @font-face rules, read from dir once.
	css func() []byte
}

// newFonts returns the fonts of the local Deadlock install, or the stand-in
// faces when this computer has none.
func newFonts() *fonts {
	return fontsIn(installFonts())
}

// fontsIn returns the fonts that serve the faces in dir, or the stand-in
// faces when dir is nil.
func fontsIn(dir fs.FS) *fonts {
	f := &fonts{dir: dir}
	f.css = sync.OnceValue(func() []byte {
		if dir == nil {
			return standInFaces()
		}
		return fontFaces(dir)
	})
	return f
}

// installFonts returns the font directory of the local Deadlock install, or
// nil when there is none.
func installFonts() fs.FS {
	// DEADLOCK_DIR names an install without Steam; otherwise Steam's
	// libraries hold it.
	steam, _ := session.FindSteam()
	if steam == nil {
		steam = &session.Steam{}
	}
	game, err := steam.Deadlock()
	if err != nil {
		return nil
	}
	dir := filepath.Join(game, filepath.FromSlash(fontsDir))
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return nil
	}
	return os.DirFS(dir)
}

// serve answers GET /fonts/<name>: fonts.css holds the page's @font-face
// rules, and any other name is one of the install's face files.
func (f *fonts) serve(w http.ResponseWriter, request *http.Request, name string) {
	if name == "fonts.css" {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		_, _ = w.Write(f.css())
		return
	}
	if f.dir == nil || !faceFile(name) || !fs.ValidPath(name) || strings.Contains(name, "/") {
		http.NotFound(w, request)
		return
	}

	// A face changes only when the game updates, so the browser may keep it
	// while the page runs.
	w.Header().Set("Cache-Control", "private, max-age=3600")
	http.ServeFileFS(w, request, f.dir, name)
}

// faceFile reports whether name is a face file Panorama loads.
func faceFile(name string) bool {
	ext := strings.ToLower(path.Ext(name))
	return ext == ".otf" || ext == ".ttf"
}

// face is one face file with the family, weight and style its tables give.
type face struct {
	file   string
	family string
	weight uint16
	italic bool
}

// fontFaces returns an @font-face rule for each face file in dir, then, for
// each family that fonts.conf assigns another in English, the same faces
// under that family's name, as Panorama draws text in English.
func fontFaces(dir fs.FS) []byte {
	// Read each face's family, weight and style.
	entries, _ := fs.ReadDir(dir, ".")
	var faces []face
	for _, entry := range entries {
		if entry.IsDir() || !faceFile(entry.Name()) {
			continue
		}
		if each, err := readFaceFile(dir, entry.Name()); err == nil {
			faces = append(faces, each)
		}
	}

	// Write each face under its own family, unless fonts.conf replaces that
	// family, then under each family that fonts.conf replaces with it.
	conf, _ := fs.ReadFile(dir, "fonts.conf")
	aliases := englishAliases(conf)
	replaced := func(family string) bool {
		return slices.ContainsFunc(aliases, func(each alias) bool { return sameFamily(each.from, family) })
	}
	var css bytes.Buffer
	css.WriteString("/* The faces of the local Deadlock install. */\n")
	for _, each := range faces {
		if !replaced(each.family) {
			writeFace(&css, each, each.family)
		}
	}
	for _, alias := range aliases {
		for _, each := range faces {
			if sameFamily(each.family, alias.to) {
				writeFace(&css, each, alias.from)
			}
		}
	}
	return css.Bytes()
}

// writeFace writes the @font-face rules that draw each in family. Panorama
// finds a family as fontconfig does, ignoring case and spaces, so a sheet's
// VALVEPulp draws in the face named VALVE Pulp; a browser ignores only case,
// so a family with spaces is written again without them.
func writeFace(css *bytes.Buffer, each face, family string) {
	// Name the family as the sheets may.
	style := "normal"
	if each.italic {
		style = "italic"
	}
	names := []string{family}
	if joined := strings.ReplaceAll(family, " ", ""); joined != family {
		names = append(names, joined)
	}

	// Write a rule for each name.
	for _, name := range names {
		if cssName(name) {
			fmt.Fprintf(css, "@font-face { font-family: %q; src: url(%q); font-weight: %d; font-style: %s; }\n",
				name, each.file, each.weight, style)
		}
	}
}

// sameFamily reports whether fontconfig takes a and b for one family: equal
// but for case and spaces.
func sameFamily(a, b string) bool {
	return strings.EqualFold(strings.ReplaceAll(a, " ", ""), strings.ReplaceAll(b, " ", ""))
}

// cssName reports whether a family name may go in a CSS string as it is.
func cssName(name string) bool {
	return name != "" && !strings.ContainsAny(name, "\"\\\n\r\f<>")
}

// alias is a family that fonts.conf replaces with another.
type alias struct {
	from, to string
}

// englishAliases returns the families fonts.conf assigns another for the
// English client, such as Radiance drawn in Retail Demo, in its order.
func englishAliases(conf []byte) []alias {
	// Read the match rules.
	var config struct {
		Matches []struct {
			Tests []struct {
				Name    string   `xml:"name,attr"`
				Compare string   `xml:"compare,attr"`
				Strings []string `xml:"string"`
			} `xml:"test"`
			Edits []struct {
				Name    string   `xml:"name,attr"`
				Mode    string   `xml:"mode,attr"`
				Strings []string `xml:"string"`
			} `xml:"edit"`
		} `xml:"match"`
	}
	decoder := xml.NewDecoder(bytes.NewReader(conf))
	decoder.Strict = false
	if decoder.Decode(&config) != nil {
		return nil
	}

	// Keep each rule that, for English alone, assigns one family to another.
	var aliases []alias
	for _, match := range config.Matches {
		var from, lang string
		for _, test := range match.Tests {
			if test.Compare != "" && test.Compare != "eq" || len(test.Strings) != 1 {
				from, lang = "", ""
				break
			}
			switch test.Name {
			case "family":
				from = strings.TrimSpace(test.Strings[0])
			case "lang":
				lang = strings.TrimSpace(test.Strings[0])
			}
		}
		if from == "" || lang != "en-us" || len(match.Tests) != 2 || len(match.Edits) != 1 {
			continue
		}
		edit := match.Edits[0]
		if edit.Name != "family" || edit.Mode != "assign" || len(edit.Strings) != 1 {
			continue
		}
		aliases = append(aliases, alias{from: from, to: strings.TrimSpace(edit.Strings[0])})
	}
	return aliases
}

// readFaceFile reads the family, weight and style of the face file name in
// dir, reading only its table directory and the tables that name them.
func readFaceFile(dir fs.FS, name string) (face, error) {
	// Open the face for reading at any offset.
	file, err := dir.Open(name)
	if err != nil {
		return face{}, err
	}
	defer file.Close()
	at, ok := file.(io.ReaderAt)
	if !ok {
		data, err := io.ReadAll(file)
		if err != nil {
			return face{}, err
		}
		at = bytes.NewReader(data)
	}

	// Read it, naming its file.
	each, err := readFace(at)
	each.file = name
	return each, err
}

// readFace reads an OpenType face's family from its name table, preferring
// the typographic family that groups its weights, and its weight and italic
// style from its OS/2 table.
func readFace(r io.ReaderAt) (face, error) {
	// Find the name and OS/2 tables in the table directory.
	var header [12]byte
	if _, err := r.ReadAt(header[:], 0); err != nil {
		return face{}, err
	}
	tables := make([]byte, 16*int(binary.BigEndian.Uint16(header[4:])))
	if _, err := r.ReadAt(tables, 12); err != nil {
		return face{}, err
	}
	table := func(tag string) ([]byte, error) {
		for record := tables; len(record) >= 16; record = record[16:] {
			if string(record[:4]) != tag {
				continue
			}
			offset := binary.BigEndian.Uint32(record[8:])
			length := binary.BigEndian.Uint32(record[12:])
			if length > 1<<20 {
				return nil, fmt.Errorf("%s table of %d bytes", tag, length)
			}
			data := make([]byte, length)
			_, err := r.ReadAt(data, int64(offset))
			return data, err
		}
		return nil, fmt.Errorf("no %s table", tag)
	}

	// The family is the typographic family, else the legacy one.
	names, err := table("name")
	if err != nil {
		return face{}, err
	}
	each := face{family: cmp.Or(faceName(names, 16), faceName(names, 1)), weight: 400}
	if each.family == "" {
		return face{}, fmt.Errorf("no family name")
	}

	// The weight and italic bit come from OS/2.
	if os2, err := table("OS/2"); err == nil && len(os2) >= 64 {
		if weight := binary.BigEndian.Uint16(os2[4:]); weight >= 1 && weight <= 1000 {
			each.weight = weight
		}
		each.italic = binary.BigEndian.Uint16(os2[62:])&1 != 0
	}
	return each, nil
}

// faceName returns the Windows Unicode name with id in a name table, in US
// English when the table has it, or empty.
func faceName(names []byte, id uint16) string {
	// Find the records and the strings they name.
	if len(names) < 6 {
		return ""
	}
	count := int(binary.BigEndian.Uint16(names[2:]))
	strs := int(binary.BigEndian.Uint16(names[4:]))

	// Take the Windows Unicode name, in US English when there is one.
	var found string
	for i := range count {
		record := names[6+12*i:]
		if len(record) < 12 {
			break
		}
		platform := binary.BigEndian.Uint16(record[0:])
		encoding := binary.BigEndian.Uint16(record[2:])
		language := binary.BigEndian.Uint16(record[4:])
		if platform != 3 || encoding != 1 || binary.BigEndian.Uint16(record[6:]) != id {
			continue
		}
		start := strs + int(binary.BigEndian.Uint16(record[10:]))
		end := start + int(binary.BigEndian.Uint16(record[8:]))
		if end > len(names) {
			continue
		}
		units := make([]uint16, (end-start)/2)
		for j := range units {
			units[j] = binary.BigEndian.Uint16(names[start+2*j:])
		}
		found = strings.TrimSpace(string(utf16.Decode(units)))
		if language == 0x409 {
			return found
		}
	}
	return found
}

// standIns stand in for the game's three text faces on a computer without
// Deadlock: Retail Demo, which the game draws Radiance with in English, for
// body text, VALVEPulp for block letters and Reaver for serif text. Each draws
// with a common system face scaled so a line of English takes the width it
// takes in the game's face, with the game face's ascent, descent and line gap,
// so text wraps and lines stack as in the game. Retail Demo holds only Latin
// letters, digits, the space, comma and full stop, so its stand-in covers just
// those and other characters fall through to the next family, as in the game.
// The numbers were measured from the game's faces against Liberation Sans and
// Liberation Serif, which share Arial's and Times New Roman's advance widths;
// each override is a share of the adjusted size, so the face's own ascent
// divided by the size. Retail Demo's sizes are the ratio of the kerned widths
// of the game's own English strings, about seven thousand of them, in the
// characters it holds; four strings in five come within 3.5% of that ratio.
// The other faces were measured over a pangram and common interface words.
var standIns = []standIn{
	{"Retail Demo", sans, "100 450", 103.40, 105.70, 24.17, 0, retailDemo},
	{"Retail Demo", sans, "451 550", 104.09, 105.01, 24.02, 0, retailDemo},
	{"Retail Demo", sansBold, "551 650", 97.54, 112.06, 25.63, 0, retailDemo},
	{"Retail Demo", sansBold, "651 1000", 98.36, 111.12, 25.42, 0, retailDemo},
	{"VALVEPulp", sansBold, "100 1000", 113.20, 79.51, 17.67, 17.67, ""},
	{"Reaver", serif, "100 500", 109.83, 100.43, 30.87, 0, ""},
	{"Reaver", serifBold, "501 650", 109.02, 101.18, 31.10, 0, ""},
	{"Reaver", serifBold, "651 1000", 110.62, 99.71, 30.64, 0, ""},
}

// The system faces the stand-ins draw with, by their full and PostScript
// names on Windows, macOS and Linux.
const (
	sans     = `local("Arial"), local("ArialMT"), local("Helvetica"), local("Liberation Sans"), local("LiberationSans")`
	sansBold = `local("Arial Bold"), local("Arial-BoldMT"), local("Helvetica Bold"), local("Helvetica-Bold"), ` +
		`local("Liberation Sans Bold"), local("LiberationSans-Bold")`
	serif     = `local("Times New Roman"), local("TimesNewRomanPSMT"), local("Times"), local("Liberation Serif"), local("LiberationSerif")`
	serifBold = `local("Times New Roman Bold"), local("TimesNewRomanPS-BoldMT"), local("Times Bold"), local("Liberation Serif Bold"), local("LiberationSerif-Bold")`
)

// retailDemo is the characters Retail Demo holds.
const retailDemo = "U+20, U+2C, U+2E, U+30-39, U+41-5A, U+61-7A, U+A0"

// standIn is a system face sized to stand in for one weight range of a game
// face.
type standIn struct {
	family  string
	src     string
	weights string
	// size, ascent, descent and gap are percents.
	size, ascent, descent, gap float64
	// characters is the unicode-range the game face covers, or empty for all.
	characters string
}

// standInFaces returns the @font-face rules of the stand-ins, each under
// its own family and under Radiance for Retail Demo, as in English.
func standInFaces() []byte {
	var css bytes.Buffer
	css.WriteString("/* No Deadlock install: system faces sized to the game's metrics. */\n")
	for _, family := range []string{"", "Radiance"} {
		for _, each := range standIns {
			if family != "" && each.family != "Retail Demo" {
				continue
			}
			fmt.Fprintf(&css, "@font-face { font-family: %q; src: %s; font-weight: %s; "+
				"size-adjust: %.2f%%; ascent-override: %.2f%%; descent-override: %.2f%%; line-gap-override: %.2f%%;",
				cmp.Or(family, each.family), each.src, each.weights, each.size, each.ascent, each.descent, each.gap)
			if each.characters != "" {
				fmt.Fprintf(&css, " unicode-range: %s;", each.characters)
			}
			css.WriteString(" }\n")
		}
	}
	return css.Bytes()
}
