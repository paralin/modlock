package server

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm/profile"
)

// TestLocateFrames names the source line of a slow frame's stack through the
// source map beside its mod's build, and passes on every event.
func TestLocateFrames(t *testing.T) {
	// The build's first line came from line 5 of main.ts.
	_, build := writeProject(t, `{"slug":"drills"}`)
	const sources = `{"version":3,"sources":["main.ts"],"names":[],"mappings":"AAIA"}`
	if err := os.WriteFile(filepath.Join(build, project.SourceMapEntry), []byte(sources), 0o644); err != nil {
		t.Fatal(err)
	}
	var passed []*control.HostEvent
	locate := locateFrames([]string{build, t.TempDir()}, func(event *control.HostEvent) { passed = append(passed, event) })

	// Report the same frame from that mod and from one with no build here.
	for mod, want := range map[string]string{"drills": filepath.Join(build, "main.ts"), "other": project.ScriptEntry} {
		frame := &profile.StackFrame{File: project.ScriptEntry, Line: 1, Column: 1}
		report := &profile.SlowFrame{Samples: &profile.StackSamples{Stacks: []*profile.HotStack{{Frames: []*profile.StackFrame{frame}}}}}
		locate(&control.HostEvent{Body: &control.HostEvent_SlowFrame{SlowFrame: &control.ModSlowFrame{Mod: mod, Report: report}}})
		if frame.GetFile() != want {
			t.Errorf("%s's frame is in %s, want %s", mod, frame.GetFile(), want)
		}
	}
	locate(&control.HostEvent{Body: &control.HostEvent_Log{Log: &control.ModLog{Text: "hello"}}})
	if len(passed) != 3 {
		t.Errorf("%d of 3 events were passed on", len(passed))
	}
}
