package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/internal/report"
	"github.com/paralin/modlock/publish"
	"golang.org/x/term"
)

// eventless are the commands whose standard output, with --json, is documents
// or text. An event there would break what a program parses.
var eventless = []string{"problem", "problems", "perf", "lobbies", "logs", "locales", "kv3", "version", "help", "h"}

// terse are the commands that print short lines: no header or fields, and
// progress without its symbol.
var terse = []string{"join", "login", "logout"}

// printer reports progress as text for a person or, with --json, as one
// cli.Event per line for a program.
type printer struct {
	// stdout and stderr are where the lines go.
	stdout, stderr io.Writer
	// color and errColor are whether each shows color.
	color, errColor bool
	// watched is whether a person reads stderr.
	watched bool
	// json prints events, and events is whether the command's output may hold
	// one that it did not ask for.
	json, events bool
	// brief keeps a person's output to short lines.
	brief bool
	// current is the running release.
	current string

	// mu keeps lines from the build and the server whole, and guards the
	// fields below.
	mu sync.Mutex
	// headed is true once a session's header printed, after which a person sees
	// an update at once.
	headed bool
	// latest is a newer release an update check found, and noticed is true
	// once the person was told about it.
	latest  string
	noticed bool
	// names holds each joined player's name by slot.
	names map[int32]string
}

// newPrinter returns the printer of the release current on this process's
// output.
func newPrinter(current string) *printer {
	return &printer{stdout: os.Stdout, stderr: os.Stderr, watched: terminal(os.Stderr), current: current}
}

// configure sets how the command named prints, before anything does.
func (p *printer) configure(json bool, command string) {
	p.json, p.events = json, !slices.Contains(eventless, command)
	p.color, p.errColor = !json && colorful(os.Stdout), colorful(os.Stderr)
	p.brief = slices.Contains(terse, command)
}

// Print prints one report: its event for a program, or its line for a person,
// who reads the event in words when it has no line.
func (p *printer) Print(one report.Report) {
	// Give a program the event.
	event := one.Event()
	if p.json {
		if event != nil {
			p.emit(event)
		}
		return
	}

	// Give a person the line.
	p.mu.Lock()
	defer p.mu.Unlock()
	if said := one.Line(); said != nil {
		p.draw(line{mark: said.Mark, label: said.Label, text: said.Text, flush: said.Mark == report.None && said.Label == ""})
		return
	}
	for _, each := range p.describe(event) {
		p.draw(each)
	}
}

// emit writes event as one JSON line.
func (p *printer) emit(event *cli.Event) {
	// Encode the event.
	data, err := event.MarshalJSON()
	if err != nil {
		return
	}

	// Write it whole.
	p.mu.Lock()
	defer p.mu.Unlock()
	_, _ = p.stdout.Write(append(data, '\n'))
}

// document prints message, the whole answer of a command, as indented JSON for a
// program, or in the words that write gives a person.
func (p *printer) document(message any, write func(io.Writer)) error {
	if !p.json {
		write(p.stdout)
		return nil
	}
	encoder := json.NewEncoder(p.stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(message)
}

// playtest prints a batch of a linked mod's events in one write, and returns a
// failed write, so that the batch is printed again.
func (p *printer) playtest(events []*publish.PlaytestEvent) error {
	// Describe each event.
	var text strings.Builder
	for _, event := range events {
		if event.GetBody() == nil {
			continue
		}
		if !p.json {
			text.WriteString(describePlaytest(event) + "\n")
			continue
		}
		data, err := (&cli.Event{Body: &cli.Event_Playtest{Playtest: event}}).MarshalJSON()
		if err != nil {
			return err
		}
		text.Write(append(data, '\n'))
	}

	// Write them whole.
	p.mu.Lock()
	defer p.mu.Unlock()
	_, err := io.WriteString(p.stdout, text.String())
	return err
}

// header prints the banner of a session, which runs command on name, with any
// update notice under it.
func (p *printer) header(command, name string) {
	// A program reads the events instead.
	if p.json {
		return
	}

	// Name the session, unless brief.
	p.mu.Lock()
	p.headed = true
	if !p.brief {
		_, _ = io.WriteString(p.stdout, "\n  "+paint(p.color, bold, "modlock "+p.current)+paint(p.color, dim, "  "+command+" "+name)+"\n\n")
	}
	p.mu.Unlock()
	p.notice()
}

// update reports latest, a newer release than the running one. A program
// gets an event at once. A person reading a session gets a framed notice in
// its header, or as soon as it is known after that; anyone else gets a line
// when the command ends.
func (p *printer) update(latest string) {
	// Tell a program.
	if p.json {
		if p.events {
			p.emit(&cli.Event{Body: &cli.Event_Update{Update: &cli.Update{Current: p.current, Latest: latest}}})
		}
		return
	}

	// Keep the newest release found, and tell a session already under way.
	p.mu.Lock()
	p.latest, p.noticed = latest, false
	headed := p.headed
	p.mu.Unlock()
	if headed {
		p.notice()
	}
}

// notice tells a person on a terminal about the newer release, once.
func (p *printer) notice() {
	// Tell only a person, about a release not yet noticed.
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.json || p.latest == "" || p.noticed || !p.watched {
		return
	}
	p.noticed = true

	// Frame it in a session, or keep it to one line after another command.
	tint := func(t tone, text string) string { return paint(p.errColor, t, text) }
	if !p.headed {
		_, _ = fmt.Fprintf(p.stderr, "%s modlock %s is out, and this is %s; run %s to install it\n",
			tint(yellow, "!"), tint(bold, p.latest), p.current, tint(cyan, "modlock update"))
		return
	}
	box := frame([]string{
		"modlock " + tint(bold+";"+green, p.latest) + " is out, and this is " + tint(dim, p.current),
		"run " + tint(cyan, "modlock update") + " to install it",
		tint(dim, "modlock config set update-check off stops this check"),
	}, func(edge string) string { return tint(yellow, edge) })
	_, _ = io.WriteString(p.stderr, "  "+strings.ReplaceAll(strings.TrimSuffix(box, "\n"), "\n", "\n  ")+"\n\n")
}

// line is one line for a person.
type line struct {
	// mark is the line's mark, drawn as a symbol.
	mark report.Mark
	// label names the fact in text. Brief output leaves such a line out.
	label string
	// lead comes before text in tone, on a line without a mark or label.
	lead string
	tone tone
	// text is the rest of the line.
	text string
	// flush leaves out the indent of a session's lines.
	flush bool
	// failure sends the line to standard error.
	failure bool
}

// symbol is how a mark shows.
type symbol struct {
	// text is the character.
	text string
	// tone is its style.
	tone tone
}

// symbols are the marks' symbols.
var symbols = map[report.Mark]symbol{
	report.Wait:   {"…", dim},
	report.Retry:  {"…", yellow},
	report.Detail: {"·", dim},
	report.Good:   {"✓", green},
	report.Ready:  {"●", green},
	report.Stand:  {"●", yellow},
	report.Arrive: {"→", cyan},
	report.Hint:   {"→", dim},
	report.Leave:  {"←", dim},
	report.Reload: {"↻", cyan},
	report.Warn:   {"!", yellow},
	report.Fail:   {"✗", red},
}

// draw writes one line. Brief output keeps the symbol only for a warning or a
// failure, and starts any other marked line with a capital. Callers hold mu.
func (p *printer) draw(l line) {
	// Choose what comes before the text.
	output, color := p.stdout, p.color
	if l.failure {
		output, color = p.stderr, p.errColor
	}
	lead, style, text := l.lead, l.tone, l.text
	if l.label != "" {
		if p.brief {
			return
		}
		lead, style = fmt.Sprintf("%-8s", l.label), dim
	}
	if drawn, marked := symbols[l.mark]; marked {
		lead, style = drawn.text, drawn.tone
		if p.brief && style != yellow && style != red {
			first, size := utf8.DecodeRuneInString(text)
			lead, text = "", string(unicode.ToUpper(first))+text[size:]
		}
	}

	// Write it whole.
	if lead != "" {
		lead = paint(color, style, lead)
		if text != "" {
			lead += " "
		}
	}
	indent := "  "
	if p.brief || l.flush {
		indent = ""
	}
	_, _ = io.WriteString(output, indent+lead+text+"\n")
}

// tone is the terminal style a piece of text shows in, as its SGR code.
type tone string

// The styles, as SGR codes.
const (
	bold   tone = "1"
	dim    tone = "2"
	red    tone = "31"
	green  tone = "32"
	yellow tone = "33"
	cyan   tone = "36"
)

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
