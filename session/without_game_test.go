package session

import (
	"context"
	"encoding/binary"
	"flag"
	"net"
	"os"
	ossignal "os/signal"
	"runtime"
	"syscall"
	"testing"
	"time"

	"github.com/paralin/modlock/src/host_app/control"
	"github.com/pkg/errors"
)

// standInHost is set in the environment of a test binary that runs as the
// session's host.
const standInHost = "MODLOCK_TEST_STAND_IN_HOST"

// testMainHook lets platform-specific test files intercept TestMain.
var testMainHook func() bool

// TestMain runs the tests, or the stand-in host in a copy of the test binary
// that a session started as its host.
func TestMain(m *testing.M) {
	if testMainHook != nil && testMainHook() {
		return
	}
	if os.Getenv(standInHost) == "" {
		os.Exit(m.Run())
	}
	if err := runStandInHost(os.Args[1:]); err != nil {
		println(err.Error())
		os.Exit(1)
	}
}

// runStandInHost answers a session as modlock-host does without a game: it
// dials the controller, reports a ready world, shows each command back as
// chat, starts the mod again on a reload, and stops it when interrupted.
func runStandInHost(args []string) error {
	// Take the arguments of a run without a game, and no others.
	flags := flag.NewFlagSet("modlock-host", flag.ContinueOnError)
	withoutGame := flags.Bool("no-game", false, "")
	address := flags.String("control", "", "")
	mod := flags.String("plugin", "", "")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if !*withoutGame {
		return errors.New("the session asked for a game")
	}
	interrupted, stop := ossignal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()

	// Report the world, then answer each request.
	conn, err := net.Dial("tcp", *address)
	if err != nil {
		return err
	}
	defer conn.Close()
	send := func(event *control.HostEvent) error {
		data, err := event.MarshalVT()
		if err != nil {
			return err
		}
		_, err = conn.Write(append(binary.LittleEndian.AppendUint32(nil, uint32(len(data))), data...))
		return err
	}
	if err := send(&control.HostEvent{Body: &control.HostEvent_Ready{Ready: &control.ServerReady{Map: *mod}}}); err != nil {
		return err
	}
	ended := make(chan error, 1)
	go func() {
		for {
			request := &control.ControlRequest{}
			if err := readMessage(conn, request); err != nil {
				ended <- err
				return
			}
			var event *control.HostEvent
			switch body := request.GetBody().(type) {
			case *control.ControlRequest_Command:
				event = &control.HostEvent{Body: &control.HostEvent_Message{Message: &control.PlayerMessage{Text: body.Command}}}
			case *control.ControlRequest_Reload:
				event = &control.HostEvent{Body: &control.HostEvent_Started{Started: &control.ModStarted{Mod: body.Reload.GetPath()}}}
			default:
				continue
			}
			if err := send(event); err != nil {
				ended <- err
				return
			}
		}
	}()

	// Report the mod's last line once interrupted.
	select {
	case err := <-ended:
		return err
	case <-interrupted.Done():
		return send(&control.HostEvent{Body: &control.HostEvent_Log{Log: &control.ModLog{Text: "stopped"}}})
	}
}

// TestStartWithoutGame runs a session with no game installed: its host starts
// directly and without one, takes commands and reloads, and when the session's
// context ends it stops its mods, whose last events still arrive.
func TestStartWithoutGame(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows interrupts no host")
	}

	// Start the session with this test binary as its host.
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MODLOCK_HOST", executable)
	t.Setenv(standInHost, "1")
	events := make(chan *control.HostEvent, 64)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	running, err := Start(ctx, Config{
		WithoutGame: true,
		Mods:        []string{"mod"},
		Launch:      true,
		HostOutput:  t.Output(),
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
