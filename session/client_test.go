package session

import (
	"context"
	"net"
	"slices"
	"testing"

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

// endedHost is a host that has already exited.
type endedHost struct{}

// Wait returns at once.
func (endedHost) Wait() error { return nil }

// Interrupt takes no request, as a game's server.
func (endedHost) Interrupt() bool { return false }

// Stop finds nothing to end.
func (endedHost) Stop() {}

// newClientSession returns a session with no host, whose client launches.
func newClientSession(t *testing.T) *Session {
	link, err := NewControl()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = link.Close() })
	controlled := make(chan struct{})
	close(controlled)
	return &Session{control: link, host: endedHost{}, controlled: controlled, stopInterface: func() {}}
}

// TestStopRestoresTheClient connects to the game a session launched, and gives
// the game its settings back when the session stops.
func TestStopRestoresTheClient(t *testing.T) {
	// Launch the client and change a setting in it.
	game := &vconsoletest.Game{}
	session := newClientSession(t)
	ready := make(chan *vconsole.Session, 1)
	config := Config{Host: host.Config{Port: DefaultPort}, VConsole: true, VConsoleReady: func(console *vconsole.Session, err error) {
		if err != nil {
			t.Error(err)
		}
		ready <- console
	}}
	if err := session.launchClient(t.Context(), config, &gameStarter{t, game}); err != nil {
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
	<-console.Client().Done()
	if slices.Contains(game.Commands(), "quit") {
		t.Error("Stop quit the player's game")
	}
}

// TestStopEndsAWaitForTheClient stops a session whose game never opens its
// console, without waiting for it.
func TestStopEndsAWaitForTheClient(t *testing.T) {
	session := newClientSession(t)
	session.console.connect(vconsole.LocalAddress(1), func(*vconsole.Session, error) { t.Error("a stopped session reported a console") })
	session.Stop()
	session.console.connect(vconsole.LocalAddress(1), nil)
	if session.console.session != nil {
		t.Error("a stopped session connected")
	}
}
