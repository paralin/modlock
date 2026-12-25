package sandbox

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm"
	"github.com/paralin/modlock/src/wasm/entities"
	"github.com/paralin/modlock/src/wasm/movement"
	"github.com/paralin/modlock/src/wasm/players"
	"github.com/tetratelabs/wazero/experimental"
)

// TestSandbox runs a Go mod that answers /hello: the stand-in player joins,
// the command reaches the mod and its chat comes back as a message, an
// unknown command and a press in a missing mod go unhandled, and a reload
// restarts the mod, whose new instance hears the player join again.
func TestSandbox(t *testing.T) {
	// Start the sandbox, keeping each event as one line.
	dist := buildHello(t)
	var mu sync.Mutex
	var events []string
	messaged := make(chan struct{}, 1)
	ctx := compileOnAllCPUs()
	box := Start(ctx, Config{
		Mods: []string{dist},
		Events: func(event *control.HostEvent) {
			mu.Lock()
			defer mu.Unlock()
			events = append(events, event.String())
			if event.GetMessage() != nil {
				messaged <- struct{}{}
			}
		},
	})
	defer box.Stop()

	// Send the commands, then reload.
	if handled, err := box.Command(ctx, "/hello"); err != nil || !handled {
		t.Fatalf("/hello: handled %v, %v", handled, err)
	}
	if handled, err := box.Command(ctx, "nope"); err != nil || handled {
		t.Fatalf("nope: handled %v, %v", handled, err)
	}

	// A claimed command runs with the next frame.
	select {
	case <-messaged:
	case <-time.After(10 * time.Second):
		t.Fatal("/hello did not answer within 10 s")
	}
	if pressed, err := box.Press(ctx, "missing", 0, "button", "", ""); err != nil || pressed {
		t.Fatalf("press in a missing mod: pressed %v, %v", pressed, err)
	}
	if err := box.Reload(ctx, dist); err != nil {
		t.Fatal(err)
	}
	box.Stop()
	if err := box.Wait(); err != nil {
		t.Fatal(err)
	}

	// Check what a server would have reported.
	want := []string{
		(&control.HostEvent{Body: &control.HostEvent_Ready{Ready: &control.ServerReady{}}}).String(),
		modLog("joined Player"),
		(&control.HostEvent{Body: &control.HostEvent_Started{Started: &control.ModStarted{Mod: "hello"}}}).String(),
		(&control.HostEvent{Body: &control.HostEvent_Joined{Joined: &control.PlayerJoined{Name: "Player", SteamId: player.GetSteamId()}}}).String(),
		(&control.HostEvent{Body: &control.HostEvent_Message{Message: &control.PlayerMessage{Mod: "hello", Text: "Hello!"}}}).String(),
		modLog("joined Player"),
		(&control.HostEvent{Body: &control.HostEvent_Started{Started: &control.ModStarted{Mod: "hello", Reloaded: true}}}).String(),
	}
	if !slices.Equal(events, want) {
		t.Fatalf("got events\n%q\nwant\n%q", events, want)
	}
}

// buildHello builds the hello mod in a new directory and returns it.
func buildHello(t *testing.T) string {
	t.Helper()
	dist := t.TempDir()
	cmd := exec.Command("go", "build", "-buildmode=c-shared", "-o", filepath.Join(dist, "mod.wasm"), "../check/testdata/hello")
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build the mod: %v\n%s", err, out)
	}
	writeHelloManifest(t, dist, "")
	return dist
}

// writeHelloManifest writes the hello mod's manifest to its build in dist,
// with more after its last field.
func writeHelloManifest(t *testing.T, dist, more string) {
	t.Helper()
	manifest := `{"slug": "hello", "version": "0.1.0", "runtime": "RUNTIME_WASM", "entry": "mod.wasm"` + more + `}`
	if err := os.WriteFile(filepath.Join(dist, "mod.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestSandboxRefusesPress refuses a layout's press the game could not carry,
// even for a mod that is not running.
func TestSandboxRefusesPress(t *testing.T) {
	box := Start(t.Context(), Config{Events: func(*control.HostEvent) {}})
	defer box.Stop()
	for _, refused := range [][2]string{
		{"buy now", ""},
		{"", "{}"},
		{"buy", string(make([]byte, 181))},
		{"buy", "\xff"},
	} {
		if pressed, err := box.Press(t.Context(), "hello", 0, "card", refused[0], refused[1]); err == nil || pressed {
			t.Errorf("press %q %q: pressed %v, %v", refused[0], refused[1], pressed, err)
		}
	}
}

// TestSandboxRefusesSlug starts no mod whose slug could name a directory other
// than the mod's own, and says why.
func TestSandboxRefusesSlug(t *testing.T) {
	for _, slug := range []string{"../../outside", "a/b", `a\\b`, "..", ""} {
		// Give a mod that would start the slug under test.
		dist := writeTrapMod(t, onRequest)
		manifest := `{"slug": "` + slug + `", "version": "0.1.0", "runtime": "RUNTIME_WASM", "entry": "mod.wasm"}`
		if err := os.WriteFile(filepath.Join(dist, "mod.json"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}

		// Play it until the sandbox reports how it went.
		settled := make(chan *control.HostEvent, 1)
		box := Start(t.Context(), Config{
			Mods:  []string{dist},
			Files: filepath.Join(t.TempDir(), "files"),
			Events: func(event *control.HostEvent) {
				if event.GetStarted() != nil || event.GetFailed() != nil {
					settled <- event
				}
			},
		})
		event := <-settled
		box.Stop()
		if err := box.Wait(); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(event.GetFailed().GetError(), "the slug") {
			t.Errorf("slug %q: got %v, want a refused slug", slug, event)
		}
	}
}

// compileOnAllCPUs returns a context under which a module compiles on every CPU.
// Under the race detector one CPU takes up to half a minute for a Go module.
func compileOnAllCPUs() context.Context {
	return experimental.WithCompilationWorkers(context.Background(), runtime.GOMAXPROCS(0))
}

// TestFrameEvent carries the tick, the time since the session began and a
// sample of each watched pawn.
func TestFrameEvent(t *testing.T) {
	g := mustGuest(t, Config{}, &Build{Manifest: &wasm.Manifest{Slug: "hud"}})
	request, _ := (&movement.WatchMovementRequest{Player: player.GetPlayer(), Watch: true}).MarshalVT()
	if reply := g.answer(&wasm.Call{Method: "WatchMovement", Request: request}); reply.GetError() != "" {
		t.Fatal(reply.GetError())
	}
	s := &Sandbox{host: g.host, tick: 9}
	event := s.frameEvent(1500 * time.Millisecond)
	if event.GetTick() != 9 || event.GetTimeSeconds() != 1.5 || len(event.GetMovement()) != 1 {
		t.Fatalf("frame event = tick %d time %v samples %d", event.GetTick(), event.GetTimeSeconds(), len(event.GetMovement()))
	}
}

// TestStoppedMod stops a mod that placed an entity and a bot while it handles a
// command, serves a call or hears of another bot. Both leave with it, as on the
// host, and the session reports one failure.
func TestStoppedMod(t *testing.T) {
	ctx := context.Background()
	for name, stop := range map[string]func(box *Sandbox) error{
		"command": func(box *Sandbox) error {
			_, err := box.Command(ctx, "stop")
			return err
		},
		"service call": func(box *Sandbox) error {
			return box.Call(ctx, &control.ModCall{Mod: "trap", Service: "example.stop.v1", Method: "stop"})
		},
		"roster report": func(box *Sandbox) error {
			return box.do(ctx, func(ctx context.Context) {
				bot, _ := (&players.BotOptions{Hero: &players.BotOptions_HeroId{HeroId: 1}}).MarshalVT()
				box.host.roster.Answer("observer", &wasm.Call{Method: "AddBot", Request: bot})
				box.announceAll(ctx)
				box.host.roster.Take("observer")
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			// Start the mod, which places both.
			var failures int
			box := Start(ctx, Config{Mods: []string{writeTrapMod(t, onRequest)}, Events: func(event *control.HostEvent) {
				if event.GetFailed() != nil {
					failures++
				}
			}})
			defer box.Stop()
			if targets, bots := countPlaced(t, box); targets != 1 || bots != 1 {
				t.Fatalf("the mod placed %d entities and %d bots, want one of each", targets, bots)
			}

			// Stop it.
			if err := stop(box); err != nil {
				t.Fatal(err)
			}
			if targets, bots := countPlaced(t, box); targets != 0 || bots != 0 {
				t.Fatalf("the stopped mod left %d entities and %d bots", targets, bots)
			}
			box.Stop()
			_ = box.Wait()
			if failures != 1 {
				t.Fatalf("reported %d failures, want 1", failures)
			}
		})
	}
}

// TestFailedReload reloads a mod with a build that places an entity and a bot
// and then traps, as its module initializes or as it first hears of the roster.
// The failure is reported, what the failed build placed goes, and the running
// instance keeps its own.
func TestFailedReload(t *testing.T) {
	ctx := context.Background()
	for name, moment := range map[string]trapMoment{"initialize": onInitialize, "first report": onFirstReport} {
		t.Run(name, func(t *testing.T) {
			var started, failed int
			box := Start(ctx, Config{Mods: []string{writeTrapMod(t, onRequest)}, Events: func(event *control.HostEvent) {
				if event.GetStarted() != nil {
					started++
				}
				if event.GetFailed() != nil {
					failed++
				}
			}})
			defer box.Stop()
			if err := box.Reload(ctx, writeTrapMod(t, moment)); err != nil {
				t.Fatal(err)
			}
			if targets, bots := countPlaced(t, box); targets != 1 || bots != 1 {
				t.Fatalf("%d entities and %d bots are left, want the running instance's one of each", targets, bots)
			}
			box.Stop()
			_ = box.Wait()
			if started != 1 || failed != 1 {
				t.Fatalf("reported %d starts and %d failures, want one of each", started, failed)
			}
		})
	}
}

// countPlaced counts the info_targets in a session's world and the bots in its
// roster.
func countPlaced(t *testing.T, box *Sandbox) (targets, bots int) {
	t.Helper()
	found, seated := &entities.EntitiesResponse{}, &players.PlayersResponse{}
	err := box.do(context.Background(), func(context.Context) {
		request, _ := (&entities.FindEntitiesRequest{ClassName: "info_target"}).MarshalVT()
		reply := box.host.world.Answer(&wasm.Manifest{Slug: "observer"}, &wasm.Call{Method: "FindEntities", Request: request})
		if err := found.UnmarshalVT(reply.GetResponse()); err != nil {
			t.Error(err)
		}
		reply = box.host.roster.Answer("observer", &wasm.Call{Method: "Players"})
		if err := seated.UnmarshalVT(reply.GetResponse()); err != nil {
			t.Error(err)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	return len(found.GetEntities()), len(seated.GetPlayers()) - 1
}
