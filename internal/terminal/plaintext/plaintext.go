// Package plaintext makes text from another person, a mod or another PC safe to
// print on a terminal, which would obey the control characters in it.
package plaintext

import (
	"strings"
	"unicode"
)

// Line returns text as one line that is safe to print on a terminal.
// Line breaks and tabs become spaces, and Text's other rules apply.
func Line(text string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '\n', '\r', '\t', '\u2028', '\u2029':
			return ' '
		default:
			return printable(r)
		}
	}, text)
}

// Text returns text without the characters that would let it move a
// terminal's cursor, change its colors or reorder what it shows. Line feeds
// and tabs stay.
func Text(text string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '\n', '\t':
			return r
		default:
			return printable(r)
		}
	}, text)
}

// printable returns r, or -1 for a control character or a character that
// changes the direction of the text after it.
func printable(r rune) rune {
	if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
		return -1
	}
	return r
}
