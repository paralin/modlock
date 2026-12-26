package session

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestNewestProton takes the highest version in any library, Experimental only
// when no numbered release is installed, and no other tool.
func TestNewestProton(t *testing.T) {
	// Set up two libraries and an installer helper.
	first, second := t.TempDir(), t.TempDir()
	install := func(library, name string) string {
		t.Helper()
		dir := filepath.Join(library, "steamapps", "common", name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "proton"), nil, 0o755); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	steam := &Steam{Libraries: []string{first, second}}
	expect := func(want string) {
		t.Helper()
		if got, err := newestProton(steam); err != nil || got != want {
			t.Fatalf("took %q, %v, want %q", got, err, want)
		}
	}

	// Without one there is nothing to run the host.
	install(first, "Proton EasyAntiCheat Runtime")
	if _, err := newestProton(steam); err == nil {
		t.Fatal("took a tool that is not a Proton")
	}

	// Each better one installed is taken.
	expect(install(second, "Proton - Experimental"))
	expect(install(first, "Proton 9.0 (Beta)"))
	newest := install(second, "Proton 10.0")
	expect(newest)
	install(first, "Proton 9.0")
	expect(newest)
}

// TestProtonCommand runs the host in its prefix, inside the runtime the Proton
// requires, with each path as Wine sees it.
func TestProtonCommand(t *testing.T) {
	// Build a command with a runtime and a translated Windows path.
	p := &Proton{Dir: "/proton", Prefix: "/prefix", Runtime: "/runtime/run", steam: &Steam{Root: "/steam"}}
	cmd := p.Command(t.Context(), "/host/modlock-host.exe", "--game-dir", WindowsPath("/games/Deadlock"))
	want := []string{"/runtime/run", "--", filepath.Join("/proton", "proton"), "runinprefix", "/host/modlock-host.exe", "--game-dir", `Z:\games\Deadlock`}
	if !slices.Equal(cmd.Args, want) {
		t.Errorf("runs %q, want %q", cmd.Args, want)
	}
	for _, entry := range []string{"STEAM_COMPAT_DATA_PATH=/prefix", "STEAM_COMPAT_CLIENT_INSTALL_PATH=/steam", "SteamAppId=" + DeadlockAppID} {
		if !slices.Contains(cmd.Env, entry) {
			t.Errorf("the environment lacks %s", entry)
		}
	}
}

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

// TestStopLeavesOtherHosts starts two hosts under Proton, stops one, and checks
// that its process tree ends while the other host keeps running.
func TestStopLeavesOtherHosts(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Proton runs only on Linux")
	}
	dir := t.TempDir()
	script := "#!/bin/sh\nshift\nsh \"$@\" &\nwait\n"
	if err := os.WriteFile(filepath.Join(dir, "proton"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(dir, "modlock-host")
	if err := os.WriteFile(program, []byte("while :; do sleep 0.1; done\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	standIn := &Proton{Dir: dir, Prefix: t.TempDir(), steam: &Steam{Root: dir}}

	start := func(control string) *Host {
		t.Helper()
		cmd := standIn.Command(t.Context(), program, "--control", control)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		host := &Host{cmd: cmd, proton: standIn, control: control}
		t.Cleanup(func() {
			host.Stop()
			_ = host.Wait()
		})
		deadline := time.Now().Add(10 * time.Second)
		for len(withArguments("/proc", "--control", control)) < 2 {
			if time.Now().After(deadline) {
				t.Fatalf("the host at %s did not start", control)
			}
			time.Sleep(time.Millisecond)
		}
		return host
	}
	base := "stand-in-" + strconv.Itoa(os.Getpid())
	stopped := start(base + ":1")
	start(base + ":10")

	stopped.Stop()
	if left := withArguments("/proc", "--control", base+":1"); len(left) != 0 {
		t.Errorf("processes %v still run the stopped host", left)
	}
	if left := withArguments("/proc", "--control", base+":10"); len(left) < 2 {
		t.Errorf("the other host has %d processes, want 2", len(left))
	}
}
