package session

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/paralin/modlock/session/host"
)

// TestLastAccount reads the account signed in last from loginusers.vdf as
// older clients write it, with a MostRecent mark, and as current clients do,
// with only sign-in times.
func TestLastAccount(t *testing.T) {
	marked := []byte(`"users"
{
	"76561198000000001"
	{
		"AccountName"		"first"
		"MostRecent"		"0"
		"Timestamp"		"1700000009"
	}
	"76561198000000002"
	{
		"AccountName"		"second"
		"MostRecent"		"1"
		"Timestamp"		"1700000001"
	}
}`)
	if got := lastAccount(marked); got != 76561198000000002 {
		t.Fatalf("marked: got %d, want the MostRecent account", got)
	}

	unmarked := []byte(`"users"
{
	"76561198000000001"
	{
		"AccountName"		"first"
		"timestamp"		"1793402493"
	}
	"76561198000000002"
	{
		"AccountName"		"second"
		"timestamp"		"1700000001"
	}
}`)
	if got := lastAccount(unmarked); got != 76561198000000001 {
		t.Fatalf("unmarked: got %d, want the latest sign-in", got)
	}
	if got := lastAccount([]byte(`"users" {}`)); got != 0 {
		t.Fatalf("empty: got %d, want zero", got)
	}
}

// TestClientOptions launches the game insecure only for a session that asks
// for its console, since an insecure game cannot join matchmaking.
func TestClientOptions(t *testing.T) {
	// A session launches a secure game unless told otherwise, even with a
	// console port set.
	server := host.Config{Port: DefaultPort}
	for _, config := range []Config{
		{Host: server, Launch: true},
		{Host: server, Launch: true, VConsolePort: 29123},
	} {
		options, port, err := clientOptions(config)
		if err != nil || port != 0 || !slices.Equal(options, []string{"-console", "-condebug", "+connect", "127.0.0.1:27067"}) {
			t.Errorf("default options %q, port %d, %v", options, port, err)
		}
	}

	// A guest joins with the same secure options.
	if options := JoinOptions("10.0.0.2:27067"); !slices.Equal(options, []string{"-console", "-condebug", "+connect", "10.0.0.2:27067"}) {
		t.Errorf("a guest's options %q", options)
	}

	// The console takes the port asked for, or a free one.
	options, port, err := clientOptions(Config{Host: server, VConsole: true, VConsolePort: 29123})
	want := []string{"-console", "-condebug", "-insecure", "-vconport", "29123", "+connect", "127.0.0.1:27067"}
	if err != nil || port != 29123 || !slices.Equal(options, want) {
		t.Errorf("console options %q, port %d, %v", options, port, err)
	}
	if _, port, err := clientOptions(Config{VConsole: true}); err != nil || port == 0 {
		t.Errorf("free port %d, %v", port, err)
	}
}

// TestFindSteam finds the installation and every library Steam lists, once,
// and the game in whichever library has it.
func TestFindSteam(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows names its Steam in the registry")
	}

	// Install Steam in the home directory, with the game in a library beside.
	home, library := t.TempDir(), t.TempDir()
	root := filepath.Join(home, ".local", "share", "Steam")
	deadlock := filepath.Join(library, "steamapps", "common", "Deadlock")
	for _, dir := range []string{filepath.Join(root, "steamapps"), deadlock} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	folders := `"libraryfolders" { "0" { "path" "` + root + `" } "1" { "path" "` + library + `" } }`
	if err := os.WriteFile(filepath.Join(root, "steamapps", "libraryfolders.vdf"), []byte(folders), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("DEADLOCK_DIR", "")

	// Find them all.
	steam, err := FindSteam()
	if err != nil {
		t.Fatal(err)
	}
	if steam.Root != root || !slices.Equal(steam.Libraries, []string{root, library}) {
		t.Fatalf("found %q with the libraries %q", steam.Root, steam.Libraries)
	}
	if dir, err := steam.Deadlock(); err != nil || dir != deadlock {
		t.Fatalf("found the game at %q, %v, want %q", dir, err, deadlock)
	}
	if steam.Account() != 0 {
		t.Fatal("named an account nobody signed in to")
	}

	// DEADLOCK_DIR names another game.
	t.Setenv("DEADLOCK_DIR", library)
	if dir, err := steam.Deadlock(); err != nil || dir != library {
		t.Fatalf("found the game at %q, %v, want %q", dir, err, library)
	}
}
