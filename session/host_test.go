package session

import (
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/paralin/modlock/src/wasm"
)

// TestHostArgumentsNameTheGameMode names a game mode to the host only for a
// session that asks for one other than the standard match.
func TestHostArgumentsNameTheGameMode(t *testing.T) {
	standard := hostArguments(HostConfig{}, nativePath)
	if slices.Contains(standard, "--game-mode") {
		t.Errorf("standard match arguments = %q", standard)
	}
	brawl := hostArguments(HostConfig{GameMode: wasm.Manifest_GAME_MODE_STREET_BRAWL}, nativePath)
	at := slices.Index(brawl, "--game-mode")
	if at < 0 || brawl[at+1] != "GAME_MODE_STREET_BRAWL" {
		t.Errorf("Street Brawl arguments = %q", brawl)
	}
}

// TestArgumentsWithoutAGame asks for no game and names no server settings,
// and still passes the mods, their storage and the controller.
func TestArgumentsWithoutAGame(t *testing.T) {
	got := hostArguments(HostConfig{
		WithoutGame: true,
		Port:        27067,
		Control:     "127.0.0.1:1",
		Mods:        []string{"mod"},
		Settings:    "settings.json",
		Files:       "files",
		Fixtures:    "fixtures.pb",
		Args:        []string{"probe"},
	}, nativePath)
	want := "--no-game --control 127.0.0.1:1 --settings settings.json --files files " +
		"--fixtures fixtures.pb --plugin mod -- probe"
	if strings.Join(got, " ") != want {
		t.Errorf("arguments = %q, want %q", got, want)
	}
}

// TestFindNative takes only a host this system runs, and says how to get
// one when MODLOCK_HOST names none.
func TestFindNative(t *testing.T) {
	// Skip on Windows, where releases ship the native host.
	if runtime.GOOS == "windows" {
		t.Skip("the released host runs on Windows")
	}
	for _, test := range []struct{ host, want string }{
		{"", "set MODLOCK_HOST"},
		{"modlock-host.exe", "names the Windows host"},
	} {
		t.Setenv("MODLOCK_HOST", test.host)
		if _, err := FindNativeHost(t.Context(), "v1.0.0"); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("MODLOCK_HOST=%q: error %v, want one with %q", test.host, err, test.want)
		}
	}
	t.Setenv("MODLOCK_HOST", "/opt/modlock/modlock-host")
	if path, err := FindNativeHost(t.Context(), "v1.0.0"); err != nil || path != "/opt/modlock/modlock-host" {
		t.Errorf("host = %q, %v", path, err)
	}
}
