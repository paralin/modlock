package session_test

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/session"
	"github.com/paralin/modlock/src/host_app/control"
)

// TestHostWithoutGameRunsTheExamples builds the hello example of each language
// and runs it in the modlock-host that MODLOCK_HOST names, started without a
// game: over the control link the world is ready, the stand-in player joins,
// the player's /hello is greeted in chat, what the example logs arrives, and
// the TypeScript example draws its menu.
func TestHostWithoutGameRunsTheExamples(t *testing.T) {
	host := os.Getenv("MODLOCK_HOST")
	if host == "" {
		t.Skip("set MODLOCK_HOST to a modlock-host built for this system")
	}

	for _, test := range []struct {
		example, log, greeting string
	}{
		{"hello-go", "first frame at tick ", "Hello from Go!"},
		{"hello-ts", "world loaded: dl_midtown", "Hello, Player!"},
		{"hello-luau", "first frame at tick ", "Hello from Luau!"},
		{"hello-python", "first frame at tick ", "Hello from Python!"},
	} {
		t.Run(test.example, func(t *testing.T) {
			// The limit outlasts the host's own cleanup, which runs first.
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			t.Cleanup(cancel)
			events := startWithoutGame(ctx, t, host, buildExample(ctx, t, test.example))

			// The host reports the world and the player, and the mod's log.
			events.until("ready", func(e *control.HostEvent) bool { return e.GetReady().GetMap() == "dl_midtown" })
			events.until("joined", func(e *control.HostEvent) bool { return e.GetJoined().GetName() == "Player" })
			events.until("log", func(e *control.HostEvent) bool { return strings.HasPrefix(e.GetLog().GetText(), test.log) })

			// The player's command reaches the mod, whose chat comes back.
			events.command("hello")
			events.until("greeting", func(e *control.HostEvent) bool { return e.GetMessage().GetText() == test.greeting })

			// The menu arrives as the player's interface.
			if test.example == "hello-ts" {
				events.command("menu")
				events.until("menu", func(e *control.HostEvent) bool {
					return e.GetUi().GetMod() == "hello-ts" && len(e.GetUi().GetChange().GetSet()) != 0
				})
			}
		})
	}
}

// buildExample builds a copy of the named example and returns its build. The
// copy sits in the repository, in a directory Git ignores, since the Go
// example builds in Modlock's module.
func buildExample(ctx context.Context, t *testing.T, name string) string {
	// Copy the example's sources, without a build someone made in place.
	t.Helper()
	dir, err := os.MkdirTemp("..", "build-example-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	source := os.DirFS(filepath.Join("..", "examples", name))
	files, err := fs.Glob(source, "*.*")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		data, err := fs.ReadFile(source, file)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, file), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Build it.
	opened, err := project.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := opened.Build(ctx, os.Stderr, project.Dev); err != nil {
		t.Fatal(err)
	}
	return opened.Output()
}

// gameless is a running host without a game, as its controller sees it.
type gameless struct {
	t      *testing.T
	ctx    context.Context
	link   *session.Control
	events chan *control.HostEvent
}

// startWithoutGame runs host with the built mod and no game until the test
// ends, and checks that it exits cleanly once its controller has gone.
func startWithoutGame(ctx context.Context, t *testing.T, host, mod string) *gameless {
	// Listen for the host, then start it.
	t.Helper()
	link, err := session.NewControl()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, host, "--no-game", "--control", link.Address(), "--plugin", mod)
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	// Keep its events, and hang up at the end, which ends the host.
	run, hangup := context.WithCancel(ctx)
	g := &gameless{t: t, ctx: ctx, link: link, events: make(chan *control.HostEvent, 1024)}
	go func() {
		defer close(g.events)
		_ = link.Run(run, func(event *control.HostEvent) { g.events <- event })
	}()
	t.Cleanup(func() {
		hangup()
		if err := cmd.Wait(); err != nil {
			t.Errorf("the host did not end cleanly: %v", err)
		}
	})
	return g
}

// command sends line as the player's command.
func (g *gameless) command(line string) {
	g.t.Helper()
	if err := g.link.Command(g.ctx, line); err != nil {
		g.t.Fatal(err)
	}
}

// until waits for an event that matches, which name describes.
func (g *gameless) until(name string, matches func(*control.HostEvent) bool) {
	g.t.Helper()
	var seen []string
	for {
		select {
		case event, ok := <-g.events:
			if !ok {
				g.t.Fatalf("the host ended before the %s event, after %q", name, seen)
			}
			if matches(event) {
				return
			}
			seen = append(seen, event.String())
		case <-g.ctx.Done():
			g.t.Fatalf("no %s event in %q", name, seen)
		}
	}
}
