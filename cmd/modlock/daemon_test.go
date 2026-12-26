package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/paralin/modlock/internal/daemon"
	"github.com/paralin/modlock/peernet"
)

// TestMain runs the daemon in place of the tests when connectDaemon starts this
// executable as one, away from the real service and only for a while.
func TestMain(m *testing.M) {
	if len(os.Args) != 2 || os.Args[1] != "daemon" {
		os.Exit(m.Run())
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out := newPrinter("dev")
	app := newApp(out)
	if err := app.RunContext(ctx, []string{"modlock", "daemon", "--origin", "http://127.0.0.1:9", "--idle", "1m"}); err != nil {
		_, _ = os.Stderr.WriteString(err.Error() + "\n")
		os.Exit(1)
	}
}

// useDaemonState keeps the daemon's files in a new short directory and stops
// the daemon after the test.
func useDaemonState(t *testing.T) {
	dir, err := os.MkdirTemp("", "modlockd")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(daemon.StateEnv, dir)
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("AppData", dir)
	t.Cleanup(func() {
		_, _ = daemon.Stop(context.Background(), dir)
		_ = os.RemoveAll(dir)
	})
}

// TestDaemonStartsWhenNeeded starts the daemon with the first command that
// needs it, reaches the same one with the next, and stops it once.
func TestDaemonStartsWhenNeeded(t *testing.T) {
	// The first status starts a daemon of this release, signed out.
	useDaemonState(t)
	first := printed(t, "daemon", "status")
	for _, want := range []string{"release  dev\n", "clients  1\n", "signed out; sign in to http://127.0.0.1:9"} {
		if !strings.Contains(first, want) {
			t.Errorf("status lacks %q:\n%s", want, first)
		}
	}

	// The second shows the same process, and a second daemon says one runs.
	pid, _, _ := strings.Cut(first, "\n")
	if again := printed(t, "daemon", "status"); !strings.HasPrefix(again, pid+"\n") {
		t.Errorf("status printed %q after %q", again, pid)
	}
	if text := printed(t, "daemon"); !strings.Contains(text, "a modlock daemon already runs") {
		t.Errorf("a second daemon printed %q", text)
	}

	// Stopping it works once, then finds nothing to stop.
	if text := printed(t, "daemon", "stop"); text != "" {
		t.Errorf("stop printed %q", text)
	}
	if text := printed(t, "daemon", "stop"); text != "no modlock daemon is running\n" {
		t.Errorf("the second stop printed %q", text)
	}
}

// TestStopWithoutAStateDirectory finds nothing to stop on a PC that never ran a
// daemon, and leaves no directory behind.
func TestStopWithoutAStateDirectory(t *testing.T) {
	useDaemonState(t)
	dir := filepath.Join(t.TempDir(), "modlock", "state")
	t.Setenv(daemon.StateEnv, dir)

	if text := printed(t, "daemon", "stop"); text != "no modlock daemon is running\n" {
		t.Errorf("stop printed %q", text)
	}
	if _, err := os.Stat(filepath.Dir(dir)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("stop made the state directory: %v", err)
	}
}

// TestProbeRefusesAPeerItCannotReach needs a peer's name, and fails on one that
// names no peer.
func TestProbeRefusesAPeerItCannotReach(t *testing.T) {
	useDaemonState(t)
	if _, err := modlock(t, "daemon", "probe"); err == nil || !strings.Contains(err.Error(), "name the other PC's peer") {
		t.Errorf("a probe of nobody returned %v", err)
	}
	if _, err := modlock(t, "daemon", "probe", "nobody"); err == nil {
		t.Error("a probe of a malformed peer worked")
	}
}

// TestCommandsReportAStateDirectoryTheyCannotUse fails each command when the
// state directory cannot be made.
func TestCommandsReportAStateDirectoryTheyCannotUse(t *testing.T) {
	useDaemonState(t)
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(daemon.StateEnv, file)

	for _, args := range [][]string{{"daemon"}, {"daemon", "status"}, {"daemon", "probe", "peer"}, {"daemon", "stop"}} {
		var path *os.PathError
		if _, err := modlock(t, args...); !errors.As(err, &path) {
			t.Errorf("modlock %v returned %v, want the path's error", args, err)
		}
	}
}

// TestAdmissionText says what to do in each state of the peer's sign-in.
func TestAdmissionText(t *testing.T) {
	for _, test := range []struct {
		peer *peernet.GetPeerResponse
		want string
	}{
		{&peernet.GetPeerResponse{Admission: peernet.AdmissionState_ADMISSION_STATE_ADMITTED, Account: "Ada"},
			"signed in as Ada at https://example.com"},
		{&peernet.GetPeerResponse{Admission: peernet.AdmissionState_ADMISSION_STATE_CONNECTING},
			"connecting to https://example.com"},
		{&peernet.GetPeerResponse{Admission: peernet.AdmissionState_ADMISSION_STATE_CONNECTING, Error: "refused"},
			"reconnecting to https://example.com: refused"},
		{&peernet.GetPeerResponse{Admission: peernet.AdmissionState_ADMISSION_STATE_REFUSED},
			"signed out of https://example.com; sign in again with modlock login"},
		{&peernet.GetPeerResponse{},
			"signed out; sign in to https://example.com with modlock login"},
	} {
		test.peer.Origin = "https://example.com"
		if got := admissionText(test.peer); got != test.want {
			t.Errorf("%v: %q, want %q", test.peer.GetAdmission(), got, test.want)
		}
	}
}
