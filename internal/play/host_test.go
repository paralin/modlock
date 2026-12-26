package play

import (
	"context"
	"encoding/binary"
	"flag"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/internal/report"
	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/pkg/errors"
)

const (
	// standInHostEnv marks a re-executed test binary acting as modlock-host.
	standInHostEnv = "MODLOCK_TEST_STAND_IN_HOST"
	// lastHostLine is printed by the stand-in host after SIGTERM, before exit.
	lastHostLine = "the host stopped its mods"
)

// TestMain runs the tests, or the stand-in host a session started.
func TestMain(m *testing.M) {
	if os.Getenv(standInHostEnv) == "" {
		os.Exit(m.Run())
	}
	if err := runStandInHost(os.Args[1:]); err != nil {
		println(err.Error())
		os.Exit(1)
	}
	os.Exit(0)
}

// runStandInHost stands in for modlock-host without a game: it dials the
// controller, reports ready, echoes commands as messages, and writes
// lastHostLine when interrupted.
func runStandInHost(args []string) error {
	// Parse the flags a gameless host accepts.
	flags := flag.NewFlagSet("modlock-host", flag.ContinueOnError)
	withoutGame := flags.Bool("no-game", false, "")
	address := flags.String("control", "", "")
	mod := flags.String("plugin", "", "")
	for _, name := range []string{"settings", "files", "fixtures"} {
		flags.String(name, "", "")
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	if !*withoutGame {
		return errors.New("the session asked for a game")
	}
	interrupted, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()

	// Dial the controller and report ready.
	conn, err := net.Dial("tcp", *address)
	if err != nil {
		return err
	}
	defer conn.Close()
	sendEvent := func(event *control.HostEvent) error {
		data, err := event.MarshalVT()
		if err != nil {
			return err
		}
		_, err = conn.Write(append(binary.LittleEndian.AppendUint32(nil, uint32(len(data))), data...))
		return err
	}
	if err := sendEvent(&control.HostEvent{Body: &control.HostEvent_Ready{Ready: &control.ServerReady{Map: *mod}}}); err != nil {
		return err
	}

	// Answer controller requests until interrupted.
	ended := make(chan error, 1)
	go func() {
		for {
			var header [4]byte
			if _, err := io.ReadFull(conn, header[:]); err != nil {
				ended <- err
				return
			}
			data := make([]byte, binary.LittleEndian.Uint32(header[:]))
			if _, err := io.ReadFull(conn, data); err != nil {
				ended <- err
				return
			}
			req := &control.ControlRequest{}
			if err := req.UnmarshalVT(data); err != nil {
				ended <- err
				return
			}
			var event *control.HostEvent
			switch body := req.GetBody().(type) {
			case *control.ControlRequest_Command:
				event = &control.HostEvent{Body: &control.HostEvent_Message{Message: &control.PlayerMessage{Text: body.Command}}}
			case *control.ControlRequest_Reload:
				event = &control.HostEvent{Body: &control.HostEvent_Started{Started: &control.ModStarted{Mod: body.Reload.GetPath()}}}
			default:
				continue
			}
			if err := sendEvent(event); err != nil {
				ended <- err
				return
			}
		}
	}()
	select {
	case err := <-ended:
		return err
	case <-interrupted.Done():
	}
	if err := sendEvent(&control.HostEvent{Body: &control.HostEvent_Log{Log: &control.ModLog{Text: "stopped"}}}); err != nil {
		return err
	}
	_, err = os.Stdout.WriteString(lastHostLine + "\n")
	return err
}

// TestHostServerKeepsTheHostsLastLines runs a mod in a host without the game,
// passes it a player's command, and interrupts it. The log holds what the host
// printed after the interrupt, and is closed once the host exited.
func TestHostServerKeepsTheHostsLastLines(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows interrupts no host")
	}

	// Start the host with a mod, away from the user's own settings.
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MODLOCK_HOST", exe)
	t.Setenv(standInHostEnv, "1")
	config(t)
	mod := t.TempDir()
	if err := os.WriteFile(filepath.Join(mod, project.ManifestFile), []byte(`{"slug":"drills"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	arrived := make(chan struct{})
	send := func(one report.Report) {
		if one.Event().GetHost().GetMessage().GetText() == "hello" {
			select {
			case <-arrived:
			default:
				close(arrived)
			}
		}
	}
	ctx, interrupt := context.WithCancel(t.Context())
	defer interrupt()
	path := filepath.Join(t.TempDir(), "logs", "server.log")
	running, err := Start(ctx, Options{SandboxHost: true, Mods: []string{mod}, LogFile: path}, send)
	if err != nil {
		t.Fatal(err)
	}
	srv, ok := running.game.(*server)
	if !ok || srv.Session == nil || !srv.Session.WithoutGame {
		t.Fatal("the server does not name its host")
	}

	// A player's command reaches it, and what only the sandbox takes does not.
	if err := running.Deliver(ctx, &cli.Input{Body: &cli.Input_Command{Command: "/hello"}}); err != nil {
		t.Error(err)
	}
	select {
	case <-arrived:
	case <-time.After(30 * time.Second):
		t.Fatal("the command did not arrive")
	}
	if err := running.Deliver(ctx, &cli.Input{Body: &cli.Input_Change{Change: &cli.Change{}}}); err == nil || !strings.Contains(err.Error(), "sandbox") {
		t.Errorf("an input change gave %v", err)
	}

	// Interrupt it.
	interrupt()
	if err := running.Wait(); err != nil {
		t.Errorf("the host did not end cleanly: %v", err)
	}
	log, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(log), lastHostLine) {
		t.Errorf("the log holds %q, %v", log, err)
	}
	if err := srv.log.Close(); !errors.Is(err, os.ErrClosed) {
		t.Errorf("the log was still open: %v", err)
	}
}
