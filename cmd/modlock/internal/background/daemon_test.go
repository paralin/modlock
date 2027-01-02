package background

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/daemon"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/cmd/modlock/internal/output/outputtest"
	"github.com/paralin/modlock/peernet"
)

// TestMain runs the daemon in place of the tests when Connect starts this
// executable as one, away from the real service and only for a while.
func TestMain(m *testing.M) {
	// Run the tests.
	if len(os.Args) != 2 || os.Args[1] != "daemon" {
		os.Exit(m.Run())
	}

	// Run the daemon as the command line does.
	if err := run(&output.Printer{Version: "dev"}, "--origin", "http://127.0.0.1:9", "--idle", "1m"); err != nil {
		_, _ = os.Stderr.WriteString(err.Error() + "\n")
		os.Exit(1)
	}
}

// run runs modlock daemon with args.
func run(out *output.Printer, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	app := &cli.App{Name: "modlock", Commands: []*cli.Command{Command(out)}}
	return app.RunContext(ctx, append([]string{"modlock", "daemon"}, args...))
}

// useState keeps the daemon's files in a new directory, whose path is short
// enough for a socket on every system, and stops the daemon after the test.
func useState(t *testing.T) string {
	t.Helper()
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
	return dir
}

// TestDaemonStartsWhenNeeded starts the daemon with the first command that
// needs it, reaches the same one with the next, and stops it once.
func TestDaemonStartsWhenNeeded(t *testing.T) {
	// The first status starts a daemon of this release, signed out.
	useState(t)
	out := &output.Printer{Version: "dev"}
	command := func(args ...string) string {
		t.Helper()
		printed, _ := outputtest.Capture(t, func() (string, error) { return "", run(out, args...) })
		return printed
	}
	first := command("status")
	for _, want := range []string{"release  dev\n", "clients  1\n", "signed out; sign in to http://127.0.0.1:9"} {
		if !strings.Contains(first, want) {
			t.Errorf("status lacks %q:\n%s", want, first)
		}
	}

	// The second shows the same process.
	pid, _, _ := strings.Cut(first, "\n")
	if again := command("status"); !strings.HasPrefix(again, pid+"\n") {
		t.Errorf("status printed %q after %q", again, pid)
	}

	// A second daemon leaves the first in place, and says so.
	if printed := command(); !strings.Contains(printed, "a modlock daemon already runs") {
		t.Errorf("a second daemon printed %q", printed)
	}

	// Stopping it works once, then finds nothing to stop.
	if printed := command("stop"); printed != "" {
		t.Errorf("stop printed %q", printed)
	}
	if printed := command("stop"); printed != "no modlock daemon is running\n" {
		t.Errorf("the second stop printed %q", printed)
	}
}

// TestStopOnExit stops the daemon when enabled, leaves it running when not,
// and stops it even when the command's context has already ended.
func TestStopOnExit(t *testing.T) {
	for _, test := range []struct {
		name    string
		enabled bool
	}{
		{name: "enabled", enabled: true},
		{name: "disabled", enabled: false},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Start a daemon as a client command would.
			dir := useState(t)
			client, err := Connect(t.Context(), "dev")
			if err != nil {
				t.Fatal(err)
			}
			if err := client.Close(); err != nil {
				t.Fatal(err)
			}

			// End the command with its context canceled, as Ctrl-C does.
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			StopOnExit(ctx, &output.Printer{Version: "dev"}, test.enabled)()

			// The daemon is gone only when the command asked.
			running, err := daemon.Stop(t.Context(), dir)
			if err != nil {
				t.Fatal(err)
			}
			if want := !test.enabled; running != want {
				t.Errorf("daemon running = %v, want %v", running, want)
			}
		})
	}
}

// TestStopOnExitWithoutDaemon leaves no state directory and prints nothing.
func TestStopOnExitWithoutDaemon(t *testing.T) {
	useState(t)
	dir := filepath.Join(t.TempDir(), "modlock", "state")
	t.Setenv(daemon.StateEnv, dir)
	printed, _ := outputtest.Capture(t, func() (string, error) {
		StopOnExit(t.Context(), &output.Printer{Version: "dev"}, true)()
		return "", nil
	})
	if printed != "" {
		t.Errorf("StopOnExit printed %q", printed)
	}
	if _, err := os.Stat(filepath.Dir(dir)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("StopOnExit made the state directory: %v", err)
	}
}

// TestStopOnExitReportsAFailure prints why the daemon did not stop, without
// failing the command.
func TestStopOnExitReportsAFailure(t *testing.T) {
	useState(t)
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(daemon.StateEnv, file)
	printed, _ := outputtest.Capture(t, func() (string, error) {
		StopOnExit(t.Context(), &output.Printer{Version: "dev"}, true)()
		return "", nil
	})
	if !strings.Contains(printed, "the modlock daemon did not stop") {
		t.Errorf("StopOnExit printed %q", printed)
	}
}

// TestStopWithoutAStateDirectory finds nothing to stop on a PC that never ran a
// daemon, and leaves no directory behind.
func TestStopWithoutAStateDirectory(t *testing.T) {
	// Name a directory nobody has made.
	useState(t)
	dir := filepath.Join(t.TempDir(), "modlock", "state")
	t.Setenv(daemon.StateEnv, dir)

	// Stopping says so and makes nothing.
	printed, _ := outputtest.Capture(t, func() (string, error) { return "", run(&output.Printer{Version: "dev"}, "stop") })
	if printed != "no modlock daemon is running\n" {
		t.Errorf("stop printed %q", printed)
	}
	if _, err := os.Stat(filepath.Dir(dir)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("stop made the state directory: %v", err)
	}
}

// TestProbeRefusesAPeerItCannotReach needs a peer's name, and fails on one that
// names no peer.
func TestProbeRefusesAPeerItCannotReach(t *testing.T) {
	useState(t)
	out := &output.Printer{Version: "dev"}
	if err := run(out, "probe"); err == nil || !strings.Contains(err.Error(), "name the other PC's peer") {
		t.Errorf("a probe of nobody returned %v", err)
	}
	if err := run(out, "probe", "nobody"); err == nil {
		t.Error("a probe of a malformed peer worked")
	}
}

// TestCommandsReportAStateDirectoryTheyCannotUse fails each command when the
// state directory cannot be made.
func TestCommandsReportAStateDirectoryTheyCannotUse(t *testing.T) {
	// A file stands where the directory belongs.
	useState(t)
	file := t.TempDir() + "/file"
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(daemon.StateEnv, file)

	// No command can use it.
	for _, args := range [][]string{nil, {"status"}, {"probe", "peer"}, {"stop"}} {
		var path *os.PathError
		if err := run(&output.Printer{Version: "dev"}, args...); !errors.As(err, &path) {
			t.Errorf("modlock daemon %v returned %v, want the path's error", args, err)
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
