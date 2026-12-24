package server

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	modcli "github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/session/host/hosttest"
	"github.com/pkg/errors"
)

// TestMain runs the tests, or the stand-in host a session started.
func TestMain(m *testing.M) { hosttest.Main(m) }

// TestHostServerKeepsTheHostsLastLines runs a mod in a host without the game,
// passes it a player's command, and interrupts it. The log holds what the host
// printed after the interrupt, and is closed once the host exited.
func TestHostServerKeepsTheHostsLastLines(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows interrupts no host")
	}

	// Start the host with a mod, away from the user's own settings.
	hosttest.Use(t)
	config := t.TempDir()
	t.Setenv("HOME", config)
	t.Setenv("XDG_CONFIG_HOME", config)
	mod := t.TempDir()
	if err := os.WriteFile(filepath.Join(mod, project.ManifestFile), []byte(`{"slug":"drills"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	out := &output.Printer{Brief: true, Version: "dev"}
	arrived := make(chan struct{})
	out.Tap(func(event *modcli.Event) {
		if event.GetHost().GetMessage().GetText() == "hello" {
			close(arrived)
		}
	})
	ctx, interrupt := context.WithCancel(t.Context())
	defer interrupt()
	path := filepath.Join(t.TempDir(), "logs", "server.log")
	running, err := Start(ctx, out, Options{SandboxHost: true}, []string{mod}, path)
	if err != nil {
		t.Fatal(err)
	}
	if running.Host() == nil || !running.Host().WithoutGame {
		t.Error("the server does not name its host")
	}

	// A player's command reaches it, and what only the sandbox takes does not.
	if note := running.Input(ctx, &modcli.Input{Body: &modcli.Input_Command{Command: "/hello"}}); note != "" {
		t.Error(note)
	}
	select {
	case <-arrived:
	case <-time.After(30 * time.Second):
		t.Fatal("the command did not arrive")
	}
	if note := running.Input(ctx, &modcli.Input{Body: &modcli.Input_Change{Change: &modcli.Change{}}}); !strings.Contains(note, "--sandbox") {
		t.Errorf("an input change gave %q", note)
	}

	// Interrupt it.
	interrupt()
	if err := running.Wait(); err != nil {
		t.Errorf("the host did not end cleanly: %v", err)
	}
	log, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(log), hosttest.LastLine) {
		t.Errorf("the log holds %q, %v", log, err)
	}
	if err := running.(*hostServer).log.Close(); !errors.Is(err, os.ErrClosed) {
		t.Errorf("the log was still open: %v", err)
	}
}

// TestCommandLine checks a game session sends the console command the
// player's game would: a press as the game's button sends it, a layout's
// press with its payload in base64url as actionCommand writes it, and a
// typed command without its optional slash.
func TestCommandLine(t *testing.T) {
	command := func(line string) *modcli.Input {
		return &modcli.Input{Body: &modcli.Input_Command{Command: line}}
	}
	press := func(action, payload string) *modcli.Input {
		return &modcli.Input{Body: &modcli.Input_Press{Press: &modcli.Press{
			Mod: "arena", Node: "card", Action: action, Payload: payload,
		}}}
	}
	cases := []struct {
		in   *modcli.Input
		want string
	}{
		{command("roll"), "roll"},
		{command("  /start  "), "start"},
		{command(""), ""},
		{press("", ""), "modlockpress arena card"},
		{press("close", ""), "modlockaction arena card close"},
		{press("vote", `{"vote":1}`), "modlockaction arena card vote eyJ2b3RlIjoxfQ"},
		{press("name", "Anaïs"), "modlockaction arena card name QW5hw69z"},
		{&modcli.Input{Body: &modcli.Input_Change{Change: &modcli.Change{Mod: "arena"}}}, ""},
	}
	for _, c := range cases {
		if got := commandLine(c.in); got != c.want {
			t.Errorf("commandLine(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}
