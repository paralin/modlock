package preview

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// fontsDir is where an install's game/citadel keeps the faces Panorama draws
// text with, beside the fonts.conf that maps the families the style sheets name
// to the faces each language uses.
const fontsDir = "panorama/fonts"

// gapFamily is the family the English client draws a character with that its
// text face lacks.
const gapFamily = "Noto Sans JP"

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

// newFonts returns the fonts of the install whose game/citadel directory is
// install, or the stand-in faces when it is empty or holds none.
func newFonts(install string) *fonts {
	dir := filepath.Join(install, filepath.FromSlash(fontsDir))
	if info, err := os.Stat(dir); install == "" || err != nil || !info.IsDir() {
		return fontsIn(nil)
	}
	return fontsIn(os.DirFS(dir))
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

// fontFaces returns an @font-face rule for each face file in dir, then, for
// each family that fonts.conf assigns another in English, the same faces
// under that family's name, as Panorama draws text in English. A character
// those faces lack, such as the percent sign in Retail Demo, draws in the
// nearest weight of gapFamily, as Pango picks it.
func fontFaces(dir fs.FS) []byte {
	// Read each face's family, weight and style.
	entries, _ := fs.ReadDir(dir, ".")
	var faces []face
	for _, entry := range entries {
		if entry.IsDir() || !faceFile(entry.Name()) {
			continue
		}
		each, err := readFaceFile(dir, entry.Name())
		if err != nil {
			continue
		}

		// A browser takes the last of two faces alike, such as VALVE Oracle and
		// its Thai face, and the game the first.
		if !slices.ContainsFunc(faces, func(other face) bool {
			return sameFamily(other.family, each.family) && other.weight == each.weight && other.italic == each.italic
		}) {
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
			writeFace(&css, each, each.family, "")
		}
	}

	// A browser takes a character from the last rule of a family and weight
	// whose range holds it, so the face that fills the gaps comes first.
	for _, alias := range aliases {
		for _, each := range faces {
			if !sameFamily(each.family, alias.to) {
				continue
			}
			if gap, ok := nearestFace(faces, gapFamily, each.weight); ok && each.ranges != "" {
				gap.weight, gap.italic = each.weight, each.italic
				writeFace(&css, gap, alias.from, "")
			}
			writeFace(&css, each, alias.from, each.ranges)
		}
	}
	return css.Bytes()
}

// nearestFace returns the face of family whose weight is nearest to weight,
// and whether the family has one.
func nearestFace(faces []face, family string, weight uint16) (face, bool) {
	var nearest face
	var found bool
	distance := func(each face) int {
		return max(int(each.weight), int(weight)) - min(int(each.weight), int(weight))
	}
	for _, each := range faces {
		if !sameFamily(each.family, family) {
			continue
		}
		if !found || distance(each) < distance(nearest) {
			nearest, found = each, true
		}
	}
	return nearest, found
}

// writeFace writes the @font-face rules that draw each in family, for the
// characters in ranges, a CSS unicode-range, or all of them, with the height
// of the game's line. Panorama
// finds a family as fontconfig does, ignoring case and spaces, so a sheet's
// VALVEPulp draws in the face named VALVE Pulp; a browser ignores only case,
// so a family with spaces is written again without them.
func writeFace(css *bytes.Buffer, each face, family, ranges string) {
	// Spell the family both ways.
	names := []string{family}
	if joined := strings.ReplaceAll(family, " ", ""); joined != family {
		names = append(names, joined)
	}

	// Write a rule for each spelling CSS can quote.
	style := "normal"
	if each.italic {
		style = "italic"
	}
	var line string
	if each.ascent != 0 {
		line = fmt.Sprintf(" ascent-override: %.2f%%; descent-override: %.2f%%; line-gap-override: 0%%;", 100*each.ascent, 100*each.descent)
	}
	if ranges != "" {
		ranges = " unicode-range: " + ranges + ";"
	}
	for _, name := range names {
		if cssName(name) {
			fmt.Fprintf(css, "@font-face { font-family: %q; src: url(%q); font-weight: %d; font-style: %s;%s%s }\n",
				name, each.file, each.weight, style, line, ranges)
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
