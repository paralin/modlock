package session

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestRequiredRuntime checks that a Proton runs in the runtime its tool
// manifest requires, found in any library, and on the host without one.
func TestRequiredRuntime(t *testing.T) {
	// Make two libraries and a writer of their files.
	root, library := t.TempDir(), t.TempDir()
	write := func(path, data string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Lay out a Proton that requires the runtime in one library.
	dir := filepath.Join(root, "steamapps", "common", "Proton - Experimental")
	write(filepath.Join(dir, "proton"), "")
	write(filepath.Join(dir, "toolmanifest.vdf"), "\"manifest\"\n{\n  \"commandline\" \"/proton %verb%\"\n  \"require_tool_appid\" \"4183110\"\n}\n")

	// Install the runtime in the other.
	write(filepath.Join(library, "steamapps", "appmanifest_4183110.acf"), "\"AppState\"\n{\n\t\"appid\"\t\t\"4183110\"\n\t\"installdir\"\t\t\"SteamLinuxRuntime_4\"\n}\n")
	run := filepath.Join(library, "steamapps", "common", "SteamLinuxRuntime_4", "run")
	write(run, "")
	steam := &Steam{Root: root, Libraries: []string{root, library}}

	// Find the runtime.
	proton := &Proton{Dir: dir, steam: steam}
	if got, err := proton.requiredRuntime(); err != nil || got != run {
		t.Fatalf("runtime %q, %v; want %q", got, err, run)
	}

	// Run on the host without a manifest.
	if err := os.Remove(filepath.Join(dir, "toolmanifest.vdf")); err != nil {
		t.Fatal(err)
	}
	if got, err := proton.requiredRuntime(); err != nil || got != "" {
		t.Fatalf("runtime %q, %v; want none", got, err)
	}
}

// TestPrepareCompletesPrefix checks that Prepare sets up a prefix that is
// missing or lacks the Steam client, and leaves a complete prefix alone.
func TestPrepareCompletesPrefix(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in proton script is a shell script")
	}

	// Stand in for Proton with a script that counts its runs and installs
	// the Steam client as its setup does.
	dir, prefix := t.TempDir(), t.TempDir()
	runs := filepath.Join(dir, "runs")
	script := "#!/bin/sh\necho \"$1\" >> '" + runs + "'\n" +
		"mkdir -p \"$STEAM_COMPAT_DATA_PATH/pfx/drive_c/Program Files (x86)/Steam\"\n" +
		"touch \"$STEAM_COMPAT_DATA_PATH/" + prefixSteamClient + "\"\n"
	if err := os.WriteFile(filepath.Join(dir, "proton"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	proton := &Proton{Dir: dir, Prefix: prefix, steam: &Steam{Root: dir}}
	count := func() int {
		t.Helper()
		data, err := os.ReadFile(runs)
		if os.IsNotExist(err) {
			return 0
		}
		if err != nil {
			t.Fatal(err)
		}
		return strings.Count(string(data), "getcompatpath\n")
	}

	// A prefix whose setup stopped before the Steam client is completed.
	if err := os.MkdirAll(filepath.Join(prefix, "pfx", "drive_c"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := proton.Prepare(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := count(); got != 1 {
		t.Fatalf("incomplete prefix: %d setups, want 1", got)
	}
	if _, err := os.Stat(filepath.Join(prefix, prefixSteamClient)); err != nil {
		t.Fatalf("incomplete prefix: %v", err)
	}

	// A complete prefix is kept as it is.
	if err := proton.Prepare(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := count(); got != 1 {
		t.Fatalf("complete prefix: %d setups, want 1", got)
	}
}
