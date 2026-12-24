package session

import (
	"context"
	"net"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/paralin/modlock/session/host"
	"github.com/paralin/modlock/source2/vconsole"
	"github.com/paralin/modlock/source2/vconsole/vconsoletest"
)

// TestClientOptions launches the game insecure only for a session that asks
// for its console, since an insecure game cannot join matchmaking.
func TestClientOptions(t *testing.T) {
	// A session launches a secure game unless told otherwise, even with a
	// console port set.
	server := host.Config{Port: DefaultPort}
	for _, config := range []Config{
		{Host: server, Launch: true},
		{Host: server, Launch: true, VConsolePort: 29123},
	} {
		options, port, err := clientOptions(config)
		if err != nil || port != 0 || !slices.Equal(options, []string{"-console", "-condebug", "+connect", "127.0.0.1:27067"}) {
			t.Errorf("default options %q, port %d, %v", options, port, err)
		}
	}

	// A guest joins with the same secure options.
	if options := JoinOptions("10.0.0.2:27067"); !slices.Equal(options, []string{"-console", "-condebug", "+connect", "10.0.0.2:27067"}) {
		t.Errorf("a guest's options %q", options)
	}

	// The console takes the port asked for, or a free one.
	options, port, err := clientOptions(Config{Host: server, VConsole: true, VConsolePort: 29123})
	want := []string{"-console", "-condebug", "-insecure", "-vconport", "29123", "+connect", "127.0.0.1:27067"}
	if err != nil || port != 29123 || !slices.Equal(options, want) {
		t.Errorf("console options %q, port %d, %v", options, port, err)
	}
	if _, port, err := clientOptions(Config{VConsole: true}); err != nil || port == 0 {
		t.Errorf("free port %d, %v", port, err)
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
	session.console = connectConsole(vconsole.LocalAddress(1), func(*vconsole.Session, error) { t.Error("a stopped session reported a console") })
	session.Stop()
	if session.console.session != nil {
		t.Error("a stopped session connected")
	}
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
