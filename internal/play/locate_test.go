package play

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm/profile"
)

// TestLocateFrames names the source line of a slow frame's stack through the
// source map beside its mod's build, and leaves other events untouched.
func TestLocateFrames(t *testing.T) {
	// The build's first line came from line 5 of main.ts.
	_, build := makeProject(t, "drills", `"entry":"mod.js"`)
	const sources = `{"version":3,"sources":["main.ts"],"names":[],"mappings":"AAIA"}`
	if err := os.WriteFile(filepath.Join(build, project.SourceMapEntry), []byte(sources), 0o644); err != nil {
		t.Fatal(err)
	}
	mods, err := readMods([]string{build})
	if err != nil {
		t.Fatal(err)
	}
	loc := newLocator(mods)

	// Report the same frame from that mod and from one with no build here.
	for name, want := range map[string]string{"drills": filepath.Join(build, "main.ts"), "other": project.ScriptEntry} {
		frame := &profile.StackFrame{File: project.ScriptEntry, Line: 1, Column: 1}
		slow := &profile.SlowFrame{Samples: &profile.StackSamples{Stacks: []*profile.HotStack{{Frames: []*profile.StackFrame{frame}}}}}
		loc.locate(&control.HostEvent{Body: &control.HostEvent_SlowFrame{SlowFrame: &control.ModSlowFrame{Mod: name, Report: slow}}})
		if frame.GetFile() != want {
			t.Errorf("%s's frame is in %s, want %s", name, frame.GetFile(), want)
		}
	}
	log := &control.HostEvent{Body: &control.HostEvent_Log{Log: &control.ModLog{Text: "hello"}}}
	loc.locate(log)
	if log.GetLog().GetText() != "hello" {
		t.Errorf("log changed to %q", log.GetLog().GetText())
	}
}
