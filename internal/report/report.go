// Package report describes an operation's progress, for a program that reads
// events and a person who reads lines.
package report

import (
	"strings"

	"github.com/paralin/modlock/cli"
)

// Report is one piece of an operation's progress: an event, a line or both.
// Only the functions below make one, so none is empty.
type Report struct {
	// event is what a program reads, or nil.
	event *cli.Event
	// line is what a person reads, or nil when the event says it.
	line *Line
}

// Func receives the reports of an operation. Several goroutines may call it.
type Func func(Report)

// Text reports plain text.
func Text(text string) Report {
	return Note(None, text)
}

// Note reports text to a person after mark, and to a program as it is.
func Note(mark Mark, text string) Report {
	return Report{event: note(text), line: &Line{Mark: mark, Text: text}}
}

// Field reports a labeled fact a person may need, such as an address.
// The label may carry spaces that align a person's columns.
func Field(label, value string) Report {
	return Report{event: note(strings.TrimSpace(label) + ": " + value), line: &Line{Label: label, Text: value}}
}

// Tell reports text that only a person needs, because a program reads the same
// from an event.
func Tell(mark Mark, text string) Report {
	return Report{line: &Line{Mark: mark, Text: text}}
}

// Event reports an event. The printer describes it to a person.
func Event(event *cli.Event) Report {
	return Report{event: event}
}

// Event returns what a program reads, or nil.
func (r Report) Event() *cli.Event {
	return r.event
}

// Line returns what a person reads, or nil when the event says it.
func (r Report) Line() *Line {
	return r.line
}

// note returns the event of a line of progress.
func note(text string) *cli.Event {
	return &cli.Event{Body: &cli.Event_Note{Note: text}}
}
