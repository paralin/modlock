package host

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/paralin/modlock/src/wasm"
)

// TestArgumentsNameTheGameMode names a game mode to the host only for a
// session that asks for one other than the standard match.
func TestArgumentsNameTheGameMode(t *testing.T) {
	standard := arguments(Config{}, "", &Game{}, nativePath)
	if slices.Contains(standard, "--game-mode") {
		t.Errorf("standard match arguments = %q", standard)
	}
	brawl := arguments(Config{GameMode: wasm.Manifest_GAME_MODE_STREET_BRAWL}, "", &Game{}, nativePath)
	at := slices.Index(brawl, "--game-mode")
	if at < 0 || brawl[at+1] != "GAME_MODE_STREET_BRAWL" {
		t.Errorf("Street Brawl arguments = %q", brawl)
	}
}

// TestArgumentsWithoutAGame asks for no game and names no server settings,
// and still passes the mods, their storage and the controller.
func TestArgumentsWithoutAGame(t *testing.T) {
	got := arguments(Config{
		Port:     27067,
		Mods:     []string{"mod"},
		Settings: "settings.json",
		Files:    "files",
		Fixtures: "fixtures.pb",
		Args:     []string{"probe"},
	}, "127.0.0.1:1", nil, nativePath)
	want := "--no-game --control 127.0.0.1:1 --settings settings.json --files files " +
		"--fixtures fixtures.pb --plugin mod -- probe"
	if strings.Join(got, " ") != want {
		t.Errorf("arguments = %q, want %q", got, want)
	}
}

// TestWaitLeavesOutputHeldOpen returns from Wait when the host has exited but a
// process it started still holds its output.
func TestWaitLeavesOutputHeldOpen(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in host is a shell script")
	}

	// Stand in for the host with a script that leaves a process behind.
	script := filepath.Join(t.TempDir(), "modlock-host")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nsleep 20 &\necho last line\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	running, err := Start(script, "", Config{Output: &output}, nil)
	if err != nil {
		t.Fatal(err)
	}

	// Wait must end long before the process does, with the host's output.
	started := time.Now()
	if err := running.Wait(); err != nil {
		t.Errorf("wait: %v", err)
	}
	if took := time.Since(started); took > 10*time.Second {
		t.Errorf("Wait took %v", took)
	}
	if !strings.Contains(output.String(), "last line") {
		t.Errorf("output = %q", output.String())
	}
}

// TestFindNative takes only a host this system runs, and says how to get
// one when MODLOCK_HOST names none.
func TestFindNative(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the released host runs on Windows")
	}
	for _, test := range []struct{ host, want string }{
		{"", "set MODLOCK_HOST"},
		{"modlock-host.exe", "names the Windows host"},
	} {
		t.Setenv("MODLOCK_HOST", test.host)
		if _, err := FindNative(t.Context(), "v1.0.0"); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("MODLOCK_HOST=%q: error %v, want one with %q", test.host, err, test.want)
		}
	}
	t.Setenv("MODLOCK_HOST", "/opt/modlock/modlock-host")
	if path, err := FindNative(t.Context(), "v1.0.0"); err != nil || path != "/opt/modlock/modlock-host" {
		t.Errorf("host = %q, %v", path, err)
	}
}
