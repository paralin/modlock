package main

import (
	"bytes"
	"encoding/json"
	"io"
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
