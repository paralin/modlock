package output

import (
	"os"
	"strings"
	"unicode/utf8"

	"golang.org/x/term"
)

// tone is the terminal style a piece of text shows in, as its SGR code.
type tone string

// ANSI SGR color and style codes used by CLI output.
const (
	bold   tone = "1"
	dim    tone = "2"
	red    tone = "31"
	green  tone = "32"
	yellow tone = "33"
	cyan   tone = "36"
)

// Mark says what a line of a session's progress is, which the symbol before it
// shows.
type Mark int

const (
	// Detail is a fact about the session.
	Detail Mark = iota
	// Working is a step under way.
	Working
	// Done is a step that succeeded.
	Done
	// Live is something that now runs or is connected.
	Live
	// Limited is something that runs without a part it could have.
	Limited
	// Retrying is a connection being made again.
	Retrying
	// Reloaded is a mod that a new build replaced.
	Reloaded
	// Joined is a player who came.
	Joined
	// Left is a player who went, or this PC leaving a session.
	Left
	// Next is what a person can do now.
	Next
	// Warning is a part that is off, or something to look at.
	Warning
	// Failure is a step that failed.
	Failure
)

// marks are each Mark's symbol and tone.
var marks = [...]struct {
	symbol string
	tone   tone
}{
	Detail:   {"·", dim},
	Working:  {"…", dim},
	Done:     {"✓", green},
	Live:     {"●", green},
	Limited:  {"●", yellow},
	Retrying: {"…", yellow},
	Reloaded: {"↻", cyan},
	Joined:   {"→", cyan},
	Left:     {"←", dim},
	Next:     {"→", dim},
	Warning:  {"!", yellow},
	Failure:  {"✗", red},
}

// terminal reports whether f is a terminal a person reads.
func terminal(f *os.File) bool {
	return term.IsTerminal(int(f.Fd()))
}

// ansi reports whether f is a terminal that obeys ANSI codes, which move the
// cursor and set color.
func ansi(f *os.File) bool {
	return terminal(f) && os.Getenv("TERM") != "dumb" && enableColor(f)
}

// colorful reports whether text for the terminal f may carry color: it is a
// terminal that shows color, and NO_COLOR does not turn color off.
func colorful(f *os.File) bool {
	return os.Getenv("NO_COLOR") == "" && ansi(f)
}

// paint returns text in tone when on is true, and text unchanged otherwise.
func paint(on bool, t tone, text string) string {
	if !on {
		return text
	}
	return "\x1b[" + string(t) + "m" + text + "\x1b[0m"
}

// frame draws a rounded box around lines, padded to the widest of them as the
// terminal shows them. edge paints the box itself.
func frame(lines []string, edge func(string) string) string {
	// Find the widest line.
	widest := 0
	for _, line := range lines {
		widest = max(widest, visible(line))
	}

	// Draw the top, each line between the sides, and the bottom.
	var out strings.Builder
	bar := strings.Repeat("─", widest+4)
	out.WriteString(edge("╭"+bar+"╮") + "\n")
	for _, line := range lines {
		out.WriteString(edge("│") + "  " + line + strings.Repeat(" ", widest-visible(line)) + "  " + edge("│") + "\n")
	}
	out.WriteString(edge("╰"+bar+"╯") + "\n")
	return out.String()
}

// visible returns how many columns text fills, skipping its color codes.
func visible(text string) int {
	columns := 0
	for escaped := false; text != ""; {
		r, size := utf8.DecodeRuneInString(text)
		text = text[size:]
		switch {
		case r == '\x1b':
			escaped = true
		case escaped && r == 'm':
			escaped = false
		case !escaped:
			columns++
		}
	}
	return columns
}

// indent moves each line of text two columns right.
func indent(text string) string {
	return "  " + strings.ReplaceAll(strings.TrimSuffix(text, "\n"), "\n", "\n  ") + "\n"
}
