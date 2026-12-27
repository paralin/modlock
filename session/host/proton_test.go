package host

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
	libraries := []string{root, library}

	// Find the runtime.
	if got, err := requiredRuntime(dir, libraries); err != nil || got != run {
		t.Fatalf("runtime %q, %v; want %q", got, err, run)
	}

	// Run on the host without a manifest.
	if err := os.Remove(filepath.Join(dir, "toolmanifest.vdf")); err != nil {
		t.Fatal(err)
	}
	if got, err := requiredRuntime(dir, libraries); err != nil || got != "" {
		t.Fatalf("runtime %q, %v; want none", got, err)
	}
}

// TestPrepareCompletesPrefix checks that prepare sets up a prefix that is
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
	standIn := &proton{dir: dir, prefix: prefix, steam: dir}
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
	if err := standIn.prepare(); err != nil {
		t.Fatal(err)
	}
	if got := count(); got != 1 {
		t.Fatalf("incomplete prefix: %d setups, want 1", got)
	}
	if _, err := os.Stat(filepath.Join(prefix, prefixSteamClient)); err != nil {
		t.Fatalf("incomplete prefix: %v", err)
	}

	// A complete prefix is kept as it is.
	if err := standIn.prepare(); err != nil {
		t.Fatal(err)
	}
	if got := count(); got != 1 {
		t.Fatalf("complete prefix: %d setups, want 1", got)
	}
}

// TestNewestProton takes the highest version in any library, Experimental only
// when no numbered release is installed, and no other tool.
func TestNewestProton(t *testing.T) {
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
	libraries := []string{first, second}
	expect := func(want string) {
		t.Helper()
		if got, err := newestProton(libraries); err != nil || got != want {
			t.Fatalf("took %q, %v, want %q", got, err, want)
		}
	}

	// Without one there is nothing to run the host.
	install(first, "Proton EasyAntiCheat Runtime")
	if _, err := newestProton(libraries); err == nil {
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
	p := &proton{dir: "/proton", prefix: "/prefix", runtime: "/runtime/run", steam: "/steam"}
	cmd := p.command("/host/modlock-host.exe", "--game-dir", windowsPath("/games/Deadlock"))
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

// TestStopLeavesOtherHosts stops one of two hosts that share a prefix. The host
// ends first, so the script around it exits by itself, and the other host keeps
// running.
func TestStopLeavesOtherHosts(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Proton runs only on Linux")
	}

	// Stand in for Proton with a script that, as Proton does, starts the host
	// in a process of its own, which outlives the script and which Wine names by
	// its Windows path. The script leaves a file when it exits by itself.
	dir := t.TempDir()
	script := "#!/bin/bash\nshift\n(exec -a 'Z:\\host\\modlock-host.exe' sh \"$@\") &\nwait\ntouch \"$0.exited\"\n"
	if err := os.WriteFile(filepath.Join(dir, "proton"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(dir, "modlock-host")
	if err := os.WriteFile(program, []byte("while :; do sleep 0.1; done\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	standIn := &proton{dir: dir, prefix: t.TempDir(), steam: dir}

	// Start two hosts and wait for the script and the host of each. The addresses
	// name this test's process, so a run beside it stays apart.
	start := func(control string) *Host {
		t.Helper()
		cmd := standIn.command(program, "--control", control)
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

	// Stop the first.
	stopped.Stop()
	if left := withArguments("/proc", "--control", base+":1"); len(left) != 0 {
		t.Errorf("processes %v still run the stopped host", left)
	}
	if _, err := os.Stat(filepath.Join(dir, "proton.exited")); err != nil {
		t.Errorf("the script around the host was killed: %v", err)
	}
	if left := withArguments("/proc", "--control", base+":10"); len(left) < 2 {
		t.Errorf("the other host has %d processes, want 2", len(left))
	}
}
