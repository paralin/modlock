package session

import (
	"context"
	"encoding/binary"
	"net"
	"os/exec"
	"slices"
	"sync"
	"testing"

	"github.com/paralin/modlock/source2/vconsole"
	"github.com/paralin/modlock/source2/vconsole/vconsoletest"
	"github.com/paralin/modlock/src/host_app/control"
)

// TestClientOptions launches the game insecure only for a session that asks
// for its console, since an insecure game cannot join matchmaking.
func TestClientOptions(t *testing.T) {
	// A session launches a secure game unless told otherwise, even with a
	// console port set.
	for _, config := range []Config{
		{Port: 27067, Launch: true},
		{Port: 27067, Launch: true, VConsolePort: 29123},
	} {
		options, port, err := clientOptions(config)
		if err != nil || port != 0 || !slices.Equal(options, []string{"-console", "-condebug", "+connect", "127.0.0.1:27067"}) {
			t.Errorf("default options %q, port %d, %v", options, port, err)
		}
	}

	// The console takes the port asked for, or a free one.
	options, port, err := clientOptions(Config{Port: 27067, VConsole: true, VConsolePort: 29123})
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

// newClientSession returns a session with no host, whose client launches.
func newClientSession(t *testing.T) *Session {
	link, err := NewControl()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = link.Close() })
	controlled := make(chan struct{})
	close(controlled)
	return &Session{control: link, host: &Host{cmd: &exec.Cmd{}}, controlled: controlled, released: make(chan struct{}, 1)}
}

// TestStopRestoresTheClient connects to the game a session launched, and gives
// the game its settings back when the session stops.
func TestStopRestoresTheClient(t *testing.T) {
	// Launch the client and change a setting in it.
	game := &vconsoletest.Game{}
	session := newClientSession(t)
	ready := make(chan *vconsole.Session, 1)
	config := Config{Port: 27067, VConsole: true, VConsoleReady: func(console *vconsole.Session, err error) {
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

// TestStopRestoresConsoleBeforeRelease checks that Stop restores the client's
// console variables before asking the host to release its players, so the
// server puts back the player's own values last.
func TestStopRestoresConsoleBeforeRelease(t *testing.T) {
	// Stand in for the host on the control link and record when Release arrives.
	link, err := NewControl()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = link.Close() })
	controlled := make(chan struct{})
	released := make(chan struct{}, 1)
	sess := &Session{control: link, host: &Host{cmd: &exec.Cmd{}}, controlled: controlled, released: released}

	var mu sync.Mutex
	var svCheatsAtRelease string
	game := &vconsoletest.Game{}
	hostDone := make(chan struct{})
	go func() {
		defer close(hostDone)
		conn, err := net.Dial("tcp", link.Address())
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		for {
			var cmd control.ControlRequest
			if err := readMessage(conn, &cmd); err != nil {
				return
			}
			if cmd.GetRelease() != nil {
				mu.Lock()
				svCheatsAtRelease = game.Var("sv_cheats")
				mu.Unlock()
				data, _ := (&control.HostEvent{Body: &control.HostEvent_Released{Released: &control.PlayersReleased{}}}).MarshalVT()
				frame := binary.LittleEndian.AppendUint32(nil, uint32(len(data)))
				_, _ = conn.Write(append(frame, data...))
				return
			}
		}
	}()
	go func() {
		defer close(controlled)
		_ = link.Run(t.Context(), func(event *control.HostEvent) {
			if event.GetReleased() != nil {
				select {
				case released <- struct{}{}:
				default:
				}
			}
		})
	}()

	// Launch the client and change sv_cheats through its console.
	ready := make(chan *vconsole.Session, 1)
	config := Config{Port: 27067, VConsole: true, VConsoleReady: func(console *vconsole.Session, err error) {
		if err != nil {
			t.Error(err)
		}
		ready <- console
	}}
	if err := sess.launchClient(t.Context(), config, &gameStarter{t, game}); err != nil {
		t.Fatal(err)
	}
	console := <-ready
	if _, err := console.Run(t.Context(), "sv_cheats 1", vconsole.Execution{}); err != nil {
		t.Fatal(err)
	}

	// Stop must restore sv_cheats to false before the host receives Release.
	sess.Stop()
	<-hostDone
	mu.Lock()
	got := svCheatsAtRelease
	mu.Unlock()
	if got != "false" {
		t.Errorf("sv_cheats when Release arrived = %q, want %q (console must restore before release)", got, "false")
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
