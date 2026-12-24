package play

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	modcli "github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/cmd/modlock/internal/server"
	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/session"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm"
)

// standInServer counts what is asked of it.
type standInServer struct{ reloads, calls, inputs, stops, waits atomic.Int32 }

func (s *standInServer) Reload(context.Context, string) error {
	s.reloads.Add(1)
	return nil
}

func (s *standInServer) Call(context.Context, *control.ModCall) error {
	s.calls.Add(1)
	return nil
}

func (s *standInServer) Input(context.Context, *modcli.Input) string {
	s.inputs.Add(1)
	return ""
}

func (s *standInServer) Host() *session.Session { return nil }

func (s *standInServer) Wait() error {
	s.waits.Add(1)
	return nil
}

func (s *standInServer) Stop() { s.stops.Add(1) }

// newTestDevelopment returns a development whose build succeeds and whose
// start returns running.
func newTestDevelopment(t *testing.T, watch bool) (*development, *standInServer) {
	running := &standInServer{}
	opened := &project.Project{Dir: t.TempDir(), Manifest: &wasm.Manifest{Slug: "arena"}}
	build := func(context.Context) error { return nil }
	start := func(context.Context) (server.Server, error) { return running, nil }
	return newDevelopment(&output.Printer{Brief: true}, opened, watch, build, start), running
}

// TestDevelopmentStartsThenReloads starts one server at the first build and
// reloads the mod in it at the next, and passes on the preview's input only
// once it runs.
func TestDevelopmentStartsThenReloads(t *testing.T) {
	dev, running := newTestDevelopment(t, true)
	if note := dev.input(t.Context(), &modcli.Input{}); note == "" || running.inputs.Load() != 0 {
		t.Errorf("input before the start gave %q", note)
	}
	dev.rebuild(t.Context())
	got, err := dev.wait(t.Context())
	if err != nil || got != server.Server(running) {
		t.Fatalf("started %v, %v", got, err)
	}
	dev.rebuild(t.Context())
	if note := dev.input(t.Context(), &modcli.Input{}); note != "" || running.inputs.Load() != 1 || running.reloads.Load() != 1 {
		t.Errorf("input gave %q; %d inputs and %d reloads", note, running.inputs.Load(), running.reloads.Load())
	}
}

// TestDevelopmentRestartsAFailedMod leaves a running mod alone when a save
// builds the same one, and starts it again when it had failed.
func TestDevelopmentRestartsAFailedMod(t *testing.T) {
	// Build one mod for every save.
	dev, running := newTestDevelopment(t, true)
	if err := os.MkdirAll(dev.project.Output(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dev.project.Output(), "mod.js"), []byte("missing(1)"), 0o600); err != nil {
		t.Fatal(err)
	}

	// The same mod is left alone while it runs.
	dev.rebuild(t.Context())
	dev.observe(&modcli.Event{Body: &modcli.Event_Host{Host: &control.HostEvent{Body: &control.HostEvent_Started{Started: &control.ModStarted{Mod: "arena"}}}}})
	dev.rebuild(t.Context())
	if got := running.reloads.Load(); got != 0 {
		t.Fatalf("a running mod reloaded %d times", got)
	}

	// Once it failed, the next save starts it, and the one after leaves it alone.
	dev.observe(&modcli.Event{Body: &modcli.Event_Host{Host: &control.HostEvent{Body: &control.HostEvent_Failed{Failed: &control.ModFailed{Mod: "arena"}}}}})
	dev.rebuild(t.Context())
	dev.rebuild(t.Context())
	if got := running.reloads.Load(); got != 1 {
		t.Fatalf("a failed mod reloaded %d times, want 1", got)
	}
}

// TestDevelopmentReportsWhyNothingRuns ends on a build that fails without
// watching, and on a server that does not start.
func TestDevelopmentReportsWhyNothingRuns(t *testing.T) {
	broken := errors.New("broken")
	dev, _ := newTestDevelopment(t, false)
	dev.build = func(context.Context) error { return broken }
	dev.run(t.Context())
	if _, err := dev.wait(t.Context()); !errors.Is(err, broken) || !strings.Contains(err.Error(), "the build failed") {
		t.Errorf("a failed build gave %v", err)
	}
	dev, _ = newTestDevelopment(t, false)
	dev.start = func(context.Context) (server.Server, error) { return nil, broken }
	dev.run(t.Context())
	if _, err := dev.wait(t.Context()); !errors.Is(err, broken) {
		t.Errorf("a failed start gave %v", err)
	}
}

// TestInterruptTakesDownAStartUnderWay interrupts the command while its server
// starts. The command waits for the start and takes the server down, so the
// mods do not stay mounted.
func TestInterruptTakesDownAStartUnderWay(t *testing.T) {
	// Interrupt during the start.
	dev, running := newTestDevelopment(t, false)
	ctx, interrupt := context.WithCancel(t.Context())
	proceed := make(chan struct{})
	dev.start = func(context.Context) (server.Server, error) {
		interrupt()
		<-proceed
		return running, nil
	}
	go dev.run(ctx)
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		if got, err := dev.wait(ctx); got != nil || err != nil {
			t.Errorf("an interrupted start gave %v, %v", got, err)
		}
	}()

	// The command ends only once the start did.
	select {
	case <-ended:
		t.Error("the command ended during the start")
	case <-time.After(50 * time.Millisecond):
	}
	close(proceed)
	<-ended
	if running.stops.Load() != 1 || running.waits.Load() != 1 {
		t.Errorf("%d stops and %d waits, want one of each", running.stops.Load(), running.waits.Load())
	}
}

// TestInterruptLeavesABuildBehind interrupts the command during a build. The
// command ends at once, and the build starts no server when it finishes.
func TestInterruptLeavesABuildBehind(t *testing.T) {
	dev, _ := newTestDevelopment(t, false)
	ctx, interrupt := context.WithCancel(t.Context())
	proceed, built := make(chan struct{}), make(chan struct{})
	dev.build = func(context.Context) error {
		interrupt()
		<-proceed
		return nil
	}
	dev.start = func(context.Context) (server.Server, error) {
		t.Error("a server started after the command ended")
		return nil, errors.New("too late")
	}
	go func() {
		defer close(built)
		dev.run(ctx)
	}()
	if got, err := dev.wait(ctx); got != nil || err != nil {
		t.Errorf("an interrupted build gave %v, %v", got, err)
	}
	close(proceed)
	<-built
}
