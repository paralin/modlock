//go:build linux

package session

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/paralin/modlock/src/host_app/control"
)

// standInEnv names the file the stand-in host appends its steps to, and makes
// this test binary run as that host.
const standInEnv = "MODLOCK_TEST_STAND_IN"

// TestMain runs the tests, or the stand-in host in a process they start.
func TestMain(m *testing.M) {
	if log := os.Getenv(standInEnv); log != "" {
		standIn(log)
		return
	}
	os.Exit(m.Run())
}

// standIn is a host without a game: it dials the control link, reports a ready
// server, answers a release, and runs until it is killed.
func standIn(log string) {
	// Write each step to the file, which outlives this process.
	step := func(name string) {
		file, _ := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		_, _ = file.WriteString(name + "\n")
		_ = file.Close()
	}
	if os.Getenv(standInEnv+"_DEAF") != "" {
		step("started")
		select {}
	}

	// Dial the control link and report a ready server.
	at := slices.Index(os.Args, "--control")
	conn, err := net.Dial("tcp", os.Args[at+1])
	if err != nil {
		return
	}
	send := func(event *control.HostEvent) {
		data, _ := event.MarshalVT()
		_, _ = conn.Write(append(binary.LittleEndian.AppendUint32(nil, uint32(len(data))), data...))
	}
	send(&control.HostEvent{Body: &control.HostEvent_Ready{Ready: &control.ServerReady{Map: "stand-in"}}})

	// Answer a release, and keep running when the controller goes away.
	for {
		request := &control.ControlRequest{}
		if err := readMessage(conn, request); errors.Is(err, io.EOF) {
			select {}
		}
		if request.GetRelease() != nil {
			step("released")
			send(&control.HostEvent{Body: &control.HostEvent_Released{Released: &control.PlayersReleased{}}})
		}
	}
}

// startStandIn starts a session of the stand-in host under a Proton that runs
// it directly, and returns the session, the host's steps, and a channel that
// receives once the server is ready.
func startStandIn(t *testing.T, ctx context.Context, deaf string) (*Session, func() []string, <-chan struct{}) {
	// Lay out a Steam, a game and a Proton whose script runs the host.
	t.Helper()
	home := t.TempDir()
	proton := filepath.Join(home, "proton")
	log := filepath.Join(home, "steps")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("DEADLOCK_DIR", filepath.Join(home, "deadlock"))
	t.Setenv("MODLOCK_PROTON", proton)
	t.Setenv("MODLOCK_HOST", os.Args[0])
	t.Setenv(standInEnv, log)
	t.Setenv(standInEnv+"_DEAF", deaf)
	if err := os.MkdirAll(filepath.Join(home, ".local", "share", "Steam", "steamapps"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(proton, 0o755); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\n[ \"$1\" = runinprefix ] || exit 0\nshift\n\"$@\" &\nwait\n"
	if err := os.WriteFile(filepath.Join(proton, "proton"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	// Start the session.
	ready := make(chan struct{}, 1)
	running, err := Start(ctx, Config{Port: DefaultPort, Events: func(event *control.HostEvent) {
		if event.GetReady() != nil {
			ready <- struct{}{}
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	return running, func() []string {
		data, _ := os.ReadFile(log)
		return strings.Fields(string(data))
	}, ready
}

// TestStopReleasesPlayers ends a session by its context, as a Ctrl-C does, and
// directly, and checks that the host releases its players before it ends, with
// every process it started.
func TestStopReleasesPlayers(t *testing.T) {
	for _, way := range []string{"context", "stop", "both"} {
		t.Run(way, func(t *testing.T) {
			// Run the server until it is ready, in a group a Ctrl-C does not reach.
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			running, steps, ready := startStandIn(t, ctx, "")
			<-ready
			group := running.host.cmd.Process.Pid
			if got, err := syscall.Getpgid(group); err != nil || got != group {
				t.Fatalf("the host runs in group %d, %v, want its own, %d", got, err, group)
			}

			// End the session.
			if way != "stop" {
				cancel()
			}
			if way != "context" {
				running.Stop()
			}
			_ = running.Wait()
			running.Stop()
			if got := steps(); !slices.Equal(got, []string{"released"}) {
				t.Fatalf("the host took the steps %v, want one release", got)
			}
			waitGone(t, group)
		})
	}
}

// TestStopBeforeTheHostConnects ends a session whose host has yet to dial the
// link, without waiting for a release nobody can answer.
func TestStopBeforeTheHostConnects(t *testing.T) {
	running, _, _ := startStandIn(t, t.Context(), "1")
	group := running.host.cmd.Process.Pid
	began := time.Now()
	running.Stop()
	_ = running.Wait()
	if took := time.Since(began); took >= releaseWait {
		t.Errorf("the session took %v to stop", took)
	}
	waitGone(t, group)
}

// TestPrepareEndsWithItsContext cancels the setup of a prefix whose tools keep
// running, as a Ctrl-C during a first start does.
func TestPrepareEndsWithItsContext(t *testing.T) {
	// Set up with a script that starts a process that outlasts it.
	dir := t.TempDir()
	started := filepath.Join(dir, "started")
	script := "#!/bin/sh\nsleep 60 &\necho $$ > " + started + ".tmp && mv " + started + ".tmp " + started + "\nwait\n"
	if err := os.WriteFile(filepath.Join(dir, "proton"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	proton := &Proton{Dir: dir, Prefix: filepath.Join(dir, "prefix"), steam: &Steam{}}
	done := make(chan error, 1)
	go func() { done <- proton.Prepare(ctx) }()

	// Cancel it once the process runs.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, err := os.Stat(started); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the setup did not start")
		}
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("the setup returned %v, want it canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the setup outlasted its context")
	}
}

// waitGone waits for every process in group to end.
func waitGone(t *testing.T, group int) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); syscall.Kill(-group, 0) == nil; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("processes of the host's group %d still run", group)
		}
	}
}
