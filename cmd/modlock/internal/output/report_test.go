package output_test

import (
	"testing"

	"github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/cmd/modlock/internal/output/outputtest"
	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/publish"
	"github.com/pkg/errors"
)

// TestReportsForAPersonAndAProgram prints each step of a command as a program's
// event, and to a person only what they do not read elsewhere.
func TestReportsForAPersonAndAProgram(t *testing.T) {
	failed := errors.Wrap(&project.CheckError{
		Err: errors.New("one problem"), Diagnostics: []*cli.Diagnostic{{File: "main.ts", Line: 3, Message: "no such name"}},
	}, "check the mod")
	for name, test := range map[string]struct {
		report  func(*output.Printer)
		person  string
		program string
	}{
		"building": {func(p *output.Printer) { p.Building("arena") }, "", `{"building":{"dir":"arena"}}`},
		"built":    {func(p *output.Printer) { p.Built("arena", nil) }, "", `{"built":{"dir":"arena","ok":true}}`},
		"failed": {func(p *output.Printer) { p.Built("arena", failed) }, "",
			`{"built":{"dir":"arena","error":"check the mod: one problem","diagnostics":[{"file":"main.ts","line":3,"message":"no such name"}]}}`},
		"published": {func(p *output.Printer) { p.Published("archive", nil, "arena.zip") }, "",
			`{"published":{"provider":"archive","location":"arena.zip"}}`},
		"linked": {func(p *output.Printer) { p.Linked(&publish.Link{Key: "secret", Slug: "arena", ModName: "Arena"}) },
			"linked to Arena (arena)\n", `{"linked":{"slug":"arena","modName":"Arena"}}`},
		"field": {func(p *output.Printer) { p.Field("host ", "here") }, "  host     here\n", `{"note":"host: here"}`},
	} {
		for json, want := range map[bool]string{false: test.person, true: test.program + "\n"} {
			printed, _ := outputtest.Capture(t, func() (string, error) {
				test.report(&output.Printer{JSON: json})
				return "", nil
			})
			if printed != want {
				t.Errorf("%s printed %q with JSON %v, want %q", name, printed, json, want)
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
		printed, _ := outputtest.Capture(t, func() (string, error) {
			out := &output.Printer{Version: "v0.1.0", Brief: brief}
			out.Header("dev", "arena")
			out.Built("mods/arena", nil)
			out.Built("mods/arena", errors.New("broken"))
			return "", nil
		})
		if printed != want {
			t.Errorf("brief %v printed %q, want %q", brief, printed, want)
		}
	}
}
