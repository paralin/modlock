// Package output prints what the command line does, as text for a person or as
// events for a program.
package output

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/internal/terminal/plaintext"
	"github.com/paralin/modlock/internal/terminal/prompt"
)

// Printer reports progress as text for a person or, with --json, as one
// cli.Event per line on standard output for a program.
type Printer struct {
	// Version is the release this command line belongs to.
	Version string
	// JSON selects the event lines.
	JSON bool
	// Brief keeps a person's output to short lines, for join and signing in:
	// no header or fields, and progress without its symbol.
	Brief bool
	// color and errColor are true when standard output and standard error
	// show color.
	color, errColor bool
	// watchers also receive every event the printer reports. Add them with
	// Tap before the first report.
	watchers []func(*cli.Event)

	// mu keeps lines from the build and the server whole, and guards the
	// fields below.
	mu sync.Mutex
	// session is true for a dev or play command, whose header carries the
	// update notice, and headed once that header printed.
	session, headed bool
	// latest is a newer release an update check found, and noticed is true
	// once the person was told about it.
	latest  string
	noticed bool
	// mod is the mod that started or reloaded last, which takes console lines.
	mod string
	// names holds each joined player's name by slot.
	names map[int32]string
}

// Configure selects the command's output policy before reports can start.
func (p *Printer) Configure(json bool, command string) {
	p.JSON = json
	p.color, p.errColor = !json && colorful(os.Stdout), colorful(os.Stderr)
	p.Brief = command == "join" || command == "login" || command == "logout"
}

// Header prints the session's banner: the version, the command and what it
// runs, then a pending update notice.
func (p *Printer) Header(command, name string) {
	// A program reads the events instead.
	if p.JSON {
		return
	}

	// Name the session, unless brief.
	p.mu.Lock()
	p.session, p.headed = true, true
	if p.Brief {
		p.mu.Unlock()
		p.Notice()
		return
	}
	_, _ = os.Stdout.WriteString("\n  " + paint(p.color, bold, "modlock "+p.Version) + paint(p.color, dim, "  "+command+" "+plaintext.Line(name)) + "\n\n")
	p.mu.Unlock()
	p.Notice()
}

// Field prints one labeled fact a person may need, such as an address.
// Brief output leaves it out.
func (p *Printer) Field(label, value string) {
	switch {
	case p.JSON:
		p.Note(strings.TrimSpace(label)+":", value)
		return
	case p.Brief:
		return
	}
	p.Line(fmt.Sprintf("  %s %s", paint(p.color, dim, fmt.Sprintf("%-8s", label)), value))
}

// Mark prints one line of a session's progress after mark's symbol. Brief
// output keeps the symbol only for a warning or a failure, and starts the
// line with a capital.
func (p *Printer) Mark(mark Mark, text string) {
	if p.JSON {
		p.Note(text)
		return
	}
	text = foreign(text)
	switch look := marks[mark]; {
	case p.Brief && look.tone != yellow && look.tone != red:
		first, size := utf8.DecodeRuneInString(text)
		p.Line(string(unicode.ToUpper(first)) + text[size:])
	default:
		p.Line(p.pad() + paint(p.color, look.tone, look.symbol) + " " + text)
	}
}

// pad returns the indent of a session's lines, which brief output leaves out.
func (p *Printer) pad() string {
	if p.Brief {
		return ""
	}
	return "  "
}

// foreign returns text that may come from a player, a mod or another PC, safe
// to print. Each further line is indented, so none can pass for a line of the
// session's own.
func foreign(text string) string {
	return strings.ReplaceAll(plaintext.Text(text), "\n", "\n    ")
}

// Line prints text, which may carry the printer's colors, as one whole line on
// standard output. The caller makes text from elsewhere safe first, with
// foreign or plaintext.Line.
func (p *Printer) Line(text string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, _ = os.Stdout.WriteString(text + "\n")
}

// failed prints a failure on standard error, naming the mod when there is
// one.
func (p *Printer) failed(mod, text string) {
	if mod != "" {
		text = mod + ": " + text
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	_, _ = os.Stderr.WriteString(p.pad() + paint(p.errColor, red, "✗") + " " + foreign(text) + "\n")
}

// Dim returns text as a person sees a detail on standard output.
func (p *Printer) Dim(text string) string {
	return paint(p.color, dim, text)
}

// Prompt returns the terminal to ask a person questions on, or nil under
// --json or when no person is at a terminal.
func (p *Printer) Prompt() *prompt.Terminal {
	if p.JSON || !terminal(os.Stdin) || !ansi(os.Stderr) {
		return nil
	}
	return prompt.NewTerminal(os.Stdin, os.Stderr, p.errColor)
}

// Update reports latest, a newer release than the running one. A program
// gets an event at once. A person reading a session gets a framed notice in
// its header, or as soon as it is known after that; anyone else gets a line
// when the command ends.
func (p *Printer) Update(latest string) {
	// Keep the newest release found.
	p.mu.Lock()
	p.latest, p.noticed = latest, false
	headed := p.headed
	p.mu.Unlock()

	// Tell a program, or a session already under way.
	if p.JSON {
		p.Emit(&cli.Event{Body: &cli.Event_Update{Update: &cli.Update{Current: p.Version, Latest: latest}}})
		return
	}
	if headed {
		p.Notice()
	}
}

// Notice tells a person on a terminal about the newer release, once.
func (p *Printer) Notice() {
	// Tell only a person, about a release not yet noticed.
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.JSON || p.latest == "" || p.noticed || !terminal(os.Stderr) {
		return
	}
	p.noticed = true

	// Frame it in a session, or keep it to one line after another command.
	paintErr := func(t tone, text string) string { return paint(p.errColor, t, text) }
	if !p.session {
		_, _ = fmt.Fprintf(os.Stderr, "%s modlock %s is out, and this is %s; run %s to install it\n",
			paintErr(yellow, "!"), paintErr(bold, p.latest), p.Version, paintErr(cyan, "modlock update"))
		return
	}
	box := frame([]string{
		"modlock " + paintErr(bold+";"+green, p.latest) + " is out, and this is " + paintErr(dim, p.Version),
		"run " + paintErr(cyan, "modlock update") + " to install it",
		paintErr(dim, "modlock config set update-check off stops this check"),
	}, func(edge string) string { return paintErr(yellow, edge) })
	_, _ = os.Stderr.WriteString(indent(box) + "\n")
}

// Note prints one line of progress.
func (p *Printer) Note(parts ...any) {
	// Send the line as an event to a program.
	text := fmt.Sprintln(parts...)
	if p.JSON {
		p.Emit(&cli.Event{Body: &cli.Event_Note{Note: text[:len(text)-1]}})
		return
	}

	// Print the line for a person.
	p.Line(plaintext.Text(text[:len(text)-1]))
}

// Tap adds watch to the watchers. Call it before the first report.
func (p *Printer) Tap(watch func(*cli.Event)) {
	p.watchers = append(p.watchers, watch)
}

// report passes event to each watcher and, for a program, writes it. It
// returns whether a program reads the output, so nothing more is printed.
func (p *Printer) report(event *cli.Event) bool {
	for _, watch := range p.watchers {
		watch(event)
	}
	if p.JSON {
		p.Emit(event)
	}
	return p.JSON
}

// Emit writes event as one JSON line.
func (p *Printer) Emit(event *cli.Event) {
	// Encode the event.
	data, err := event.MarshalJSON()
	if err != nil {
		return
	}

	// Write the line whole.
	p.mu.Lock()
	defer p.mu.Unlock()
	_, _ = os.Stdout.Write(append(data, '\n'))
}
