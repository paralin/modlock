package preview

import (
	"bytes"
	"cmp"
	"fmt"
)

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
			fmt.Fprintf(&css, "@font-face { font-family: %q; src: %s; font-weight: %s;", cmp.Or(family, each.family), each.src, each.weights)
			fmt.Fprintf(&css, " size-adjust: %.2f%%; ascent-override: %.2f%%; descent-override: %.2f%%; line-gap-override: %.2f%%;",
				each.size, each.ascent, each.descent, each.gap)
			if each.characters != "" {
				fmt.Fprintf(&css, " unicode-range: %s;", each.characters)
			}
			css.WriteString(" }\n")
		}
	}
	return css.Bytes()
}
