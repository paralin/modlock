package sandbox

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/paralin/modlock/sandbox/hostcall"
	"github.com/paralin/modlock/src/wasm"
	"github.com/tetratelabs/wazero"
)

// TestTwin builds one mod three ways and plays pairs of them in a Twin: two
// builds that differ only in the order of their start commands match, though
// each draws random numbers and reads the clock, and a build whose frame log
// differs diverges at the first such frame with both lines named.
func TestTwin(t *testing.T) {
	ctx := compileOnAllCPUs()

	// Build the mod as written, with its start commands reversed, and with
	// another dagger.
	dir := t.TempDir()
	build := func(name string, flags ...string) []byte {
		path := filepath.Join(dir, name+".wasm")
		args := append([]string{"build", "-buildmode=c-shared", "-o", path}, flags...)
		cmd := exec.Command("go", append(args, "./testdata/twin")...)
		cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v\n%s", name, err, out)
		}
		module, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return module
	}
	written := build("written")
	reordered := build("reordered", "-ldflags=-X 'main.order=sv_hibernate_when_empty 0,citadel_koth_enabled 0,sv_cheats 1'")
	copied := build("copied", "-ldflags=-X main.dagger=0")

	// play runs a pair through the sandbox's session. The pairs share a cache,
	// so the reference compiles once.
	cache := wazero.NewCompilationCache()
	t.Cleanup(func() { _ = cache.Close(ctx) })
	play := func(reference, candidate []byte) (*Twin, error) {
		twin, err := NewTwin(ctx, TwinBuild{Module: reference}, TwinBuild{Module: candidate}, nil, cache)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = twin.Close(ctx) })
		return twin, twin.Play(ctx, "dl_midtown", 90)
	}

	// The reordered commands compare as a set.
	if twin, err := play(written, reordered); err != nil {
		t.Fatalf("reordered start commands: %v", err)
	} else if twin.Events() != 3+90 {
		t.Fatalf("played %d events, want %d", twin.Events(), 3+90)
	}

	// The other dagger diverges at frame 30, the 33rd event.
	_, err := play(written, copied)
	var divergence *Divergence
	if !errors.As(err, &divergence) {
		t.Fatalf("other dagger: got %v, want a divergence", err)
	}
	if divergence.Event != 33 || divergence.Method != "Frame" {
		t.Fatalf("diverged at event %d (%s), want 33 (Frame): %v", divergence.Event, divergence.Method, divergence)
	}
	t.Log(divergence)
}

// TestCompareCalls names the first place two builds' calls part, and compares
// a run of server commands as a set.
func TestCompareCalls(t *testing.T) {
	encode := func(method string, request hostcall.Message) *wasm.Call {
		data, _ := request.MarshalVT()
		return &wasm.Call{Method: method, Request: data}
	}
	say := func(line string) *wasm.Call { return encode("Log", &wasm.LogRequest{Message: line}) }
	run := func(command string) *wasm.Call {
		return encode("ServerCommand", &wasm.ServerCommandRequest{Command: command})
	}
	for name, c := range map[string]struct {
		reference, candidate []*wasm.Call
		// wantReference and wantCandidate describe where they part, or are
		// empty when the calls match.
		wantReference, wantCandidate string
	}{
		"same":             {[]*wasm.Call{say("a"), run("x"), run("y")}, []*wasm.Call{say("a"), run("y"), run("x")}, "", ""},
		"other line":       {[]*wasm.Call{say("a")}, []*wasm.Call{say("b")}, `calls Log "a"`, `calls Log "b"`},
		"other method":     {[]*wasm.Call{say("a")}, []*wasm.Call{{Method: "Players"}}, `calls Log "a"`, "calls Players with 0 bytes "},
		"left one out":     {[]*wasm.Call{say("a")}, nil, `calls Log "a"`, "calls nothing more"},
		"made one more":    {nil, []*wasm.Call{say("a")}, "calls nothing more", `calls Log "a"`},
		"other command":    {[]*wasm.Call{run("x")}, []*wasm.Call{run("y")}, `sends ServerCommand "x"`, `sends ServerCommand "y"`},
		"command added":    {[]*wasm.Call{run("x")}, []*wasm.Call{run("x"), run("y")}, "sends 1 server commands", `sends ServerCommand "y"`},
		"command left out": {[]*wasm.Call{run("x"), run("y")}, []*wasm.Call{run("x")}, `sends ServerCommand "y"`, "sends 1 server commands without it"},
	} {
		t.Run(name, func(t *testing.T) {
			twin := &Twin{made: c.candidate}
			for _, call := range c.reference {
				twin.recorded = append(twin.recorded, twinCall{call: call})
			}
			reference, candidate, ok := twin.compare()
			if reference != c.wantReference || candidate != c.wantCandidate || ok != (c.wantReference == "") {
				t.Fatalf("compared as %q and %q (same: %v), want %q and %q", reference, candidate, ok, c.wantReference, c.wantCandidate)
			}
		})
	}
}

// TestCompareScripts checks that two scripts' Log calls match whatever their
// text, and that a Log call only one of them makes does not.
func TestCompareScripts(t *testing.T) {
	say := func(line string) *wasm.Call {
		data, _ := (&wasm.LogRequest{Message: line}).MarshalVT()
		return &wasm.Call{Method: "Log", Request: data}
	}
	twin := &Twin{sources: [2][]byte{{0}, {0}}, recorded: []twinCall{{call: say("at main.ts:3")}}, made: []*wasm.Call{say("at mod.js:1")}}
	if reference, candidate, ok := twin.compare(); !ok {
		t.Errorf("another stack parts the scripts: %q and %q", reference, candidate)
	}
	twin.made = nil
	if _, _, ok := twin.compare(); ok {
		t.Error("a missing line matches")
	}
}
