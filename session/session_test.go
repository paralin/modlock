package session

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/paralin/modlock/session/host"
	"github.com/paralin/modlock/session/host/hosttest"
	"github.com/paralin/modlock/session/internal/console"
	"github.com/paralin/modlock/source2/vconsole"
	"github.com/paralin/modlock/source2/vconsole/vconsoletest"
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

// TestStartRefusals starts no session where the game cannot run, and says what
// is missing. Only a missing game is ErrNoGame, on which a caller may run the
// mods without one.
func TestStartRefusals(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("only Linux finds Steam in the home directory and runs the host through Proton")
	}

	// Find a host, but neither Steam nor the game.
	hosttest.Use(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("DEADLOCK_DIR", "")
	t.Setenv("MODLOCK_PROTON", "")
	refused := func(want string, noGame bool) {
		t.Helper()
		_, err := Start(t.Context(), Config{Events: func(event *control.HostEvent) { t.Errorf("reported %v", event) }})
		if err == nil || !strings.Contains(err.Error(), want) || errors.Is(err, ErrNoGame) != noGame {
			t.Fatalf("refused with %v, want %q (ErrNoGame: %v)", err, want, noGame)
		}
	}
	refused("cannot find Steam", true)

	// Install Steam, then the game, which still has no Proton to run in.
	if err := os.MkdirAll(filepath.Join(home, ".local", "share", "Steam", "steamapps"), 0o755); err != nil {
		t.Fatal(err)
	}
	refused("cannot find Deadlock", true)
	t.Setenv("DEADLOCK_DIR", emptyGame(t))
	refused("cannot find Proton", false)
}

// TestAnswerEndsEachForwardedCall answers the host's forwarded calls with the
// service's reply, its error, or the refusal of a session that forwards none.
func TestAnswerEndsEachForwardedCall(t *testing.T) {
	link, err := NewControl()
	if err != nil {
		t.Fatal(err)
	}
	defer link.Close()
	turns := make(chan struct{}, maxAnswers)

	// The service sees the call as the host sent it.
	call := &control.ServiceCall{Id: 7, Mod: "arena", Service: "Drills", Method: "list", Payload: []byte("{}")}
	reply := func(_ context.Context, got *control.ServiceCall) ([]byte, error) {
		if got.GetMod() != "arena" || got.GetMethod() != "list" || string(got.GetPayload()) != "{}" {
			t.Errorf("the service got %v", got)
		}
		return []byte("[]"), nil
	}
	failed := func(context.Context, *control.ServiceCall) ([]byte, error) { return nil, errors.New("refused") }
	silent := func(context.Context, *control.ServiceCall) ([]byte, error) { return nil, errors.New("") }

	// Each answer carries the call's id and the outcome.
	for _, check := range []struct {
		name           string
		fn             func(context.Context, *control.ServiceCall) ([]byte, error)
		payload, error string
	}{
		{"reply", reply, "[]", ""},
		{"error", failed, "", "refused"},
		{"empty error", silent, "", "the service failed"},
		{"no forwarder", nil, "", "this session forwards no services"},
	} {
		answer(t.Context(), link, check.fn, turns, call)
		ended := (<-link.requests).GetAnswer()
		if ended.GetId() != 7 || string(ended.GetPayload()) != check.payload || ended.GetError() != check.error {
			t.Errorf("%s: answered %v, want payload %q error %q", check.name, ended, check.payload, check.error)
		}
	}
	if len(turns) != 0 {
		t.Errorf("%d turns still held", len(turns))
	}
}

// gameStarter starts a stand-in game when the session launches the client.
type gameStarter struct {
	t    *testing.T
	game *vconsoletest.Game
}

// LaunchDeadlock serves the game on the port its options name.
func (s *gameStarter) LaunchDeadlock(_ context.Context, options ...string) error {
	listener, err := net.Listen("tcp", "127.0.0.1:"+options[slices.Index(options, "-vconport")+1])
	if err != nil {
		return err
	}
	s.game.Serve(s.t, listener)
	return nil
}

// standInProcess is a host a test ends, which counts how often it is stopped.
type standInProcess struct {
	exited chan struct{}
	stops  atomic.Int32
}

// Wait waits for the test, or Stop, to end the host.
func (p *standInProcess) Wait() error {
	<-p.exited
	return nil
}

// Interrupt takes no request, as a game's server.
func (p *standInProcess) Interrupt() bool { return false }

// Stop ends the host.
func (p *standInProcess) Stop() {
	if p.stops.Add(1) == 1 {
		close(p.exited)
	}
}

// newClientSession returns a session with a stand-in host and no link to it,
// whose client launches.
func newClientSession(t *testing.T) (*Session, *standInProcess) {
	t.Helper()
	link, err := NewControl()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = link.Close() })
	controlled := make(chan struct{})
	close(controlled)
	running := &standInProcess{exited: make(chan struct{})}
	return &Session{control: link, host: running, controlled: controlled, stopOnDone: func() bool { return true }}, running
}

// TestStopRestoresTheClient connects to the game a session launched, and gives
// the game its settings back when the session stops.
func TestStopRestoresTheClient(t *testing.T) {
	// Launch the client and change a setting in it.
	game := &vconsoletest.Game{}
	session, running := newClientSession(t)
	ready := make(chan *vconsole.Session, 1)
	config := Config{Host: host.Config{Port: DefaultPort}, Launch: true, VConsole: true, VConsoleReady: func(console *vconsole.Session, err error) {
		if err != nil {
			t.Error(err)
		}
		ready <- console
	}}
	if err := session.play(t.Context(), config, &gameStarter{t, game}); err != nil {
		t.Fatal(err)
	}
	console := <-ready
	if console == nil {
		t.Fatal("no console")
	}
	if _, err := console.Run(t.Context(), "sv_cheats 1", vconsole.Execution{}); err != nil {
		t.Fatal(err)
	}
	if game.Var("sv_cheats") != "1" || game.Var("engine_no_focus_sleep") != "0" {
		t.Fatalf("sv_cheats %s, engine_no_focus_sleep %s", game.Var("sv_cheats"), game.Var("engine_no_focus_sleep"))
	}

	// Stop, twice, as an ended context and its caller do.
	session.Stop()
	session.Stop()
	if game.Var("sv_cheats") != "false" || game.Var("engine_no_focus_sleep") != "50" {
		t.Errorf("after Stop, sv_cheats %s, engine_no_focus_sleep %s", game.Var("sv_cheats"), game.Var("engine_no_focus_sleep"))
	}
	if stops := running.stops.Load(); stops != 1 {
		t.Errorf("two calls of Stop ended the host %d times", stops)
	}
	<-console.Client().Done()
	if slices.Contains(game.Commands(), "quit") {
		t.Error("Stop quit the player's game")
	}
}

// TestStopEndsAWaitForTheClient stops a session whose game never opens its
// console, without waiting for it.
func TestStopEndsAWaitForTheClient(t *testing.T) {
	session, _ := newClientSession(t)
	session.console = console.Connect(vconsole.LocalAddress(1), func(*vconsole.Session, error) { t.Error("a stopped session reported a console") })
	session.Stop()
}

// launchCounter counts the launches of the client, and calls during while one
// is under way.
type launchCounter struct {
	launches int
	during   func()
}

// LaunchDeadlock counts the launch.
func (c *launchCounter) LaunchDeadlock(context.Context, ...string) error {
	c.launches++
	if c.during != nil {
		c.during()
	}
	return nil
}

// TestSessionLaunchesOnce launches the client at the first ready server alone,
// and at none once the session stopped, its host exited or it was told not to.
func TestSessionLaunchesOnce(t *testing.T) {
	launching := Config{Host: host.Config{Port: DefaultPort}, Launch: true}
	for _, test := range []struct {
		name   string
		config Config
		before func(*Session, *standInProcess)
		want   int
	}{
		{"running", launching, func(*Session, *standInProcess) {}, 1},
		{"stopped", launching, func(s *Session, _ *standInProcess) { s.Stop() }, 0},
		{"host exited", launching, func(s *Session, p *standInProcess) { p.Stop(); _ = s.Wait() }, 0},
		{"no launch", Config{}, func(*Session, *standInProcess) {}, 0},
		{"no game", Config{Launch: true, WithoutGame: true}, func(*Session, *standInProcess) {}, 0},
	} {
		session, running := newClientSession(t)
		test.before(session, running)
		starter := &launchCounter{}
		for range 2 {
			if err := session.play(t.Context(), test.config, starter); err != nil {
				t.Fatal(err)
			}
		}
		if starter.launches != test.want {
			t.Errorf("%s: %d launches, want %d", test.name, starter.launches, test.want)
		}
	}
}

// TestStopWaitsForALaunch stops a session while its client launches. The stop
// waits for the launch, so it never ends the host under a client on its way.
func TestStopWaitsForALaunch(t *testing.T) {
	session, running := newClientSession(t)
	stopped := make(chan struct{})
	starter := &launchCounter{during: func() {
		go func() {
			defer close(stopped)
			session.Stop()
		}()
		select {
		case <-running.exited:
			t.Error("Stop ended the host during the launch")
		case <-time.After(50 * time.Millisecond):
		}
	}}
	if err := session.play(t.Context(), Config{Launch: true}, starter); err != nil {
		t.Fatal(err)
	}
	<-stopped
	if starter.launches != 1 || running.stops.Load() != 1 {
		t.Errorf("%d launches and %d stops, want one of each", starter.launches, running.stops.Load())
	}
}
