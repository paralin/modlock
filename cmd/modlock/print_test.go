package main

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/internal/report"
	"github.com/paralin/modlock/publish"
	"github.com/paralin/modlock/src/host_app/control"
)

// TestUpdateNoticeLeavesDocumentsWhole checks that a command that prints a
// document prints only that when a newer release is out, and that a command
// that prints events still reports the release.
func TestUpdateNoticeLeavesDocumentsWhole(t *testing.T) {
	// Print a document.
	var printed bytes.Buffer
	out := &printer{stdout: &printed, stderr: io.Discard, current: "v0.0.1"}
	out.configure(true, "problems")
	out.update("v9.9.9")
	if err := out.document(&publish.DiagnosticsResponse{Problems: []*publish.Problem{{Id: "p1"}}}, nil); err != nil {
		t.Fatal(err)
	}
	if !json.Valid(printed.Bytes()) {
		t.Errorf("problems printed %q", printed.String())
	}

	// Print an event.
	printed.Reset()
	out.configure(true, "build")
	out.update("v9.9.9")
	if want := "{\"update\":{\"current\":\"v0.0.1\",\"latest\":\"v9.9.9\"}}\n"; printed.String() != want {
		t.Errorf("build printed %q, want %q", printed.String(), want)
	}
}

// TestPrint checks what each kind of report prints for a person, in brief and
// for a program.
func TestPrint(t *testing.T) {
	joined := &control.HostEvent{Body: &control.HostEvent_Joined{Joined: &control.PlayerJoined{Slot: 1, Name: "Ada"}}}
	left := &control.HostEvent{Body: &control.HostEvent_Left{Left: &control.PlayerLeft{Slot: 1}}}
	chat := &control.HostEvent{Body: &control.HostEvent_Chat{Chat: &control.PlayerChat{Name: "Ada", Text: "hi"}}}
	host := func(event *control.HostEvent) report.Report {
		return report.Event(&cli.Event{Body: &cli.Event_Host{Host: event}})
	}
	reports := []report.Report{
		report.Text("built here"), report.Note(report.Good, "ready to go"), report.Note(report.Warn, "careful"),
		report.Field("host", "a.exe"), report.Tell(report.Hint, "look"), host(joined), host(left), host(chat),
	}
	for _, c := range []struct {
		name string
		out  *printer
		want string
	}{
		{"person", &printer{}, "built here\n  ✓ ready to go\n  ! careful\n  host     a.exe\n  → look\n  → Ada joined\n  ← Ada left\n  Ada: hi\n"},
		{"brief", &printer{brief: true}, "built here\nReady to go\n! careful\nLook\nAda joined\nAda left\nAda: hi\n"},
		{"program", &printer{json: true}, `{"note":"built here"}
{"note":"ready to go"}
{"note":"careful"}
{"note":"host: a.exe"}
{"host":{"joined":{"slot":1,"name":"Ada"}}}
{"host":{"left":{"slot":1}}}
{"host":{"chat":{"name":"Ada","text":"hi"}}}
`},
	} {
		var printed bytes.Buffer
		c.out.stdout = &printed
		for _, one := range reports {
			c.out.Print(one)
		}
		if printed.String() != c.want {
			t.Errorf("%s: printed\n%s\nwant\n%s", c.name, printed.String(), c.want)
		}
	}
}

// TestFailureGoesToStandardError keeps a mod's failure out of standard output.
func TestFailureGoesToStandardError(t *testing.T) {
	var printed, failed bytes.Buffer
	out := &printer{stdout: &printed, stderr: &failed}
	out.Print(report.Event(&cli.Event{Body: &cli.Event_Host{Host: &control.HostEvent{Body: &control.HostEvent_Failed{
		Failed: &control.ModFailed{Mod: "demo", Error: "boom"},
	}}}}))
	if printed.Len() != 0 || failed.String() != "  ✗ demo: boom\n" {
		t.Errorf("printed %q and %q", printed.String(), failed.String())
	}
}

// TestMarkFitsItsReader prints a mark's symbol for a person, a plain sentence
// in brief output unless something is wrong, and a note for a program.
func TestMarkFitsItsReader(t *testing.T) {
	for _, test := range []struct {
		out  *printer
		mark report.Mark
		want string
	}{
		{&printer{}, report.Good, "  ✓ the mod started"},
		{&printer{brief: true}, report.Good, "The mod started"},
		{&printer{brief: true}, report.Warn, "! the mod started"},
		{&printer{brief: true}, report.Fail, "✗ the mod started"},
		{&printer{json: true}, report.Warn, "{\"note\":\"the mod started\"}"},
	} {
		var printed bytes.Buffer
		test.out.stdout = &printed
		test.out.Print(report.Note(test.mark, "the mod started"))
		if printed.String() != test.want+"\n" {
			t.Errorf("printed %q, want %q", printed.String(), test.want)
		}
	}
}

// TestReportsForAPersonAndAProgram prints each step of a command as a program's
// event, and to a person only what they do not read elsewhere.
func TestReportsForAPersonAndAProgram(t *testing.T) {
	for name, test := range map[string]struct {
		one     report.Report
		person  string
		program string
	}{
		"building": {report.Event(&cli.Event{Body: &cli.Event_Building{Building: &cli.Building{Dir: "arena"}}}), "", "{\"building\":{\"dir\":\"arena\"}}"},
		"built":    {report.Event(&cli.Event{Body: &cli.Event_Built{Built: &cli.Built{Dir: "arena", Ok: true}}}), "", "{\"built\":{\"dir\":\"arena\",\"ok\":true}}"},
		"failed": {report.Event(&cli.Event{Body: &cli.Event_Built{Built: &cli.Built{
			Dir: "arena", Error: "check the mod: one problem",
			Diagnostics: []*cli.Diagnostic{{File: "main.ts", Line: 3, Message: "no such name"}},
		}}}), "", "{\"built\":{\"dir\":\"arena\",\"error\":\"check the mod: one problem\",\"diagnostics\":[{\"file\":\"main.ts\",\"line\":3,\"message\":\"no such name\"}]}}"},
		"published": {report.Event(&cli.Event{Body: &cli.Event_Published{Published: &cli.Published{Provider: "archive", Location: "arena.zip"}}}), "",
			"{\"published\":{\"provider\":\"archive\",\"location\":\"arena.zip\"}}"},
		"linked": {report.Event(&cli.Event{Body: &cli.Event_Linked{Linked: &cli.Linked{Slug: "arena", ModName: "Arena"}}}),
			"linked to Arena (arena)\n", "{\"linked\":{\"slug\":\"arena\",\"modName\":\"Arena\"}}"},
		"field": {report.Field("host ", "here"), "  host     here\n", "{\"note\":\"host: here\"}"},
	} {
		for jsonOut, want := range map[bool]string{false: test.person, true: test.program + "\n"} {
			var printed bytes.Buffer
			out := &printer{stdout: &printed, json: jsonOut}
			out.Print(test.one)
			if printed.String() != want {
				t.Errorf("%s printed %q with JSON %v, want %q", name, printed.String(), jsonOut, want)
			}
		}
	}
}

// TestSessionMarksGoodBuilds heads a session with its command, then marks each
// build that worked. Brief output has neither.
func TestSessionMarksGoodBuilds(t *testing.T) {
	for brief, want := range map[bool]string{
		false: "\n  modlock v0.1.0  dev arena\n\n  ✓ built arena\n",
		true:  "",
	} {
		var printed bytes.Buffer
		out := &printer{stdout: &printed, stderr: io.Discard, current: "v0.1.0", brief: brief}
		out.header("dev", "arena")
		out.Print(report.Event(&cli.Event{Body: &cli.Event_Built{Built: &cli.Built{Dir: "mods/arena", Ok: true}}}))
		out.Print(report.Event(&cli.Event{Body: &cli.Event_Built{Built: &cli.Built{Dir: "mods/arena", Error: "broken"}}}))
		if printed.String() != want {
			t.Errorf("brief %v printed %q, want %q", brief, printed.String(), want)
		}
	}
}

// TestFrameFitsWhatIsSeen draws a box as wide as its widest line looks, so
// color codes do not push its side out.
func TestFrameFitsWhatIsSeen(t *testing.T) {
	box := frame([]string{paint(true, bold+";"+green, "v1"), "run it"}, func(edge string) string { return edge })
	got := "  " + strings.ReplaceAll(strings.TrimSuffix(box, "\n"), "\n", "\n  ") + "\n"
	const want = "  ╭──────────╮\n  │  \x1b[1;32mv1\x1b[0m      │\n  │  run it  │\n  ╰──────────╯\n"
	if got != want {
		t.Errorf("drew:\n%s\nwant:\n%s", got, want)
	}
	if got := visible(paint(true, red, "✗ é")); got != 3 {
		t.Errorf("the text fills %d columns, want 3", got)
	}
}
