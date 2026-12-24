// Package hosttest stands in for modlock-host in tests, so a session starts,
// answers and ends with a real process where no host is built.
package hosttest

import (
	"context"
	"encoding/binary"
	"flag"
	"io"
	"net"
	"os"
	"os/signal"
	"syscall"
	"testing"

	"github.com/paralin/modlock/src/host_app/control"
	"github.com/pkg/errors"
)

// standIn is set in the environment of a test program that runs as the
// session's host.
const standIn = "MODLOCK_TEST_STAND_IN_HOST"

// LastLine is what the stand-in host prints on its console once interrupted,
// just before it exits.
const LastLine = "the host stopped its mods"

// Main runs the tests of m, or the stand-in host in a copy of the test program
// that a session started as its host. Call it from TestMain.
func Main(m *testing.M) {
	if os.Getenv(standIn) == "" {
		os.Exit(m.Run())
	}
	if err := run(os.Args[1:]); err != nil {
		println(err.Error())
		os.Exit(1)
	}
	os.Exit(0)
}

// Use has the sessions t starts run a copy of this test program as their host.
func Use(t *testing.T) {
	// Name this program as the host, and tell the copy to stand in for it.
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MODLOCK_HOST", executable)
	t.Setenv(standIn, "1")
}

// run answers a session as modlock-host does without a game: it dials the
// controller, reports a ready world, shows each command back as a message,
// starts the mod again on a reload, and stops it when interrupted.
func run(args []string) error {
	// Take the arguments of a run without a game, and no others.
	flags := flag.NewFlagSet("modlock-host", flag.ContinueOnError)
	withoutGame := flags.Bool("no-game", false, "")
	address := flags.String("control", "", "")
	mod := flags.String("plugin", "", "")
	for _, name := range []string{"settings", "files", "fixtures"} {
		flags.String(name, "", "")
	}

	// Refuse a run with a game.
	if err := flags.Parse(args); err != nil {
		return err
	}
	if !*withoutGame {
		return errors.New("the session asked for a game")
	}
	interrupted, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()

	// Report the world, then answer each request.
	conn, err := net.Dial("tcp", *address)
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := send(conn, &control.HostEvent{Body: &control.HostEvent_Ready{Ready: &control.ServerReady{Map: *mod}}}); err != nil {
		return err
	}
	ended := make(chan error, 1)
	go func() { ended <- answer(conn) }()

	// Report the mod's last line once interrupted.
	select {
	case err := <-ended:
		return err
	case <-interrupted.Done():
	}
	if err := send(conn, &control.HostEvent{Body: &control.HostEvent_Log{Log: &control.ModLog{Text: "stopped"}}}); err != nil {
		return err
	}
	_, err = os.Stdout.WriteString(LastLine + "\n")
	return err
}

// answer answers the controller's requests until conn fails.
func answer(conn net.Conn) error {
	for {
		// Read one framed request.
		var header [4]byte
		if _, err := io.ReadFull(conn, header[:]); err != nil {
			return err
		}
		data := make([]byte, binary.LittleEndian.Uint32(header[:]))
		if _, err := io.ReadFull(conn, data); err != nil {
			return err
		}
		request := &control.ControlRequest{}
		if err := request.UnmarshalVT(data); err != nil {
			return err
		}

		// Show that it arrived.
		var event *control.HostEvent
		switch body := request.GetBody().(type) {
		case *control.ControlRequest_Command:
			event = &control.HostEvent{Body: &control.HostEvent_Message{Message: &control.PlayerMessage{Text: body.Command}}}
		case *control.ControlRequest_Reload:
			event = &control.HostEvent{Body: &control.HostEvent_Started{Started: &control.ModStarted{Mod: body.Reload.GetPath()}}}
		default:
			continue
		}
		if err := send(conn, event); err != nil {
			return err
		}
	}
}

// send writes one framed event to the controller.
func send(conn net.Conn, event *control.HostEvent) error {
	data, err := event.MarshalVT()
	if err != nil {
		return err
	}
	_, err = conn.Write(append(binary.LittleEndian.AppendUint32(nil, uint32(len(data))), data...))
	return err
}
