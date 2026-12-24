package session

import (
	"context"
	"runtime"
	"testing"
	"time"

	"github.com/paralin/modlock/session/host"
	"github.com/paralin/modlock/session/host/hosttest"
	"github.com/paralin/modlock/src/host_app/control"
)

// TestMain runs the tests, or the stand-in host a session started.
func TestMain(m *testing.M) { hosttest.Main(m) }

// TestStartWithoutGame runs a session with no game installed: its host starts
// directly and without one, takes commands and reloads, and when the session's
// context ends it stops its mods, whose last events still arrive.
func TestStartWithoutGame(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows interrupts no host")
	}

	// Start the session with this test binary as its host.
	hosttest.Use(t)
	events := make(chan *control.HostEvent, 64)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	running, err := Start(ctx, Config{
		WithoutGame: true,
		Host:        host.Config{Mods: []string{"mod"}, Output: t.Output()},
		Launch:      true,
		Events:      func(event *control.HostEvent) { events <- event },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer running.Stop()
	until := func(name string, matches func(*control.HostEvent) bool) {
		t.Helper()
		limit := time.After(30 * time.Second)
		for {
			select {
			case event := <-events:
				if matches(event) {
					return
				}
			case <-limit:
				t.Fatalf("no %s event", name)
			}
		}
	}

	// The mod runs, and takes a command and a rebuilt mod.
	until("ready", func(e *control.HostEvent) bool { return e.GetReady().GetMap() == "mod" })
	if err := running.Command(ctx, "hello"); err != nil {
		t.Fatal(err)
	}
	until("message", func(e *control.HostEvent) bool { return e.GetMessage().GetText() == "hello" })
	if err := running.Reload(ctx, "rebuilt"); err != nil {
		t.Fatal(err)
	}
	until("started", func(e *control.HostEvent) bool { return e.GetStarted().GetMod() == "rebuilt" })

	// Ending the context stops the host in its own time.
	cancel()
	if err := running.Wait(); err != nil {
		t.Errorf("the host did not end cleanly: %v", err)
	}
	until("last", func(e *control.HostEvent) bool { return e.GetLog().GetText() == "stopped" })
}
