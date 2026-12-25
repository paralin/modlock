package scriptcbuild

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// fakeCompiler writes a compiler that runs the shell script body in the
// entry's directory, and returns its path.
func fakeCompiler(t *testing.T, body string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake compiler is a shell script")
	}
	compiler := filepath.Join(t.TempDir(), "scriptc")
	if err := os.WriteFile(compiler, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return compiler
}

// TestBuild checks that a build returns the module the compiler writes, and
// that a compiler which crashes once is run again.
func TestBuild(t *testing.T) {
	compiler := fakeCompiler(t, `if [ ! -e ran ]; then touch ran; kill -SEGV $$; fi
echo "/mirror/main.ts: note" >&2
printf built > mod.wasm
`)
	var output bytes.Buffer
	built, err := build(t.Context(), compiler, "pack", t.TempDir(), strings.NewReplacer("/mirror", "mod"), &output)
	if err != nil || string(built) != "built" {
		t.Fatalf("built %q, %v; want the compiler's module", built, err)
	}
	if text := output.String(); strings.Count(text, "compiling again") != 1 || !strings.HasSuffix(text, "mod/main.ts: note\n") {
		t.Errorf("printed %q, want one retry and the named diagnostic", text)
	}
}

// TestBuildFails checks what a failed build reports: the first error by its
// source, the exit of a compiler that names none, a missing module, and a
// compiler that keeps crashing.
func TestBuildFails(t *testing.T) {
	names := strings.NewReplacer("/mirror", "mod")
	for name, test := range map[string]struct{ body, want string }{
		"error":     {"printf 'warn\\n/mirror/main.ts:3:5 - error SC1: no\\n/mirror/b.ts:1:1 - error SC2: no\\n' >&2; exit 1", "cannot compile the mod: mod/main.ts:3:5 - error SC1: no"},
		"no error":  {"exit 3", "exit status 3"},
		"no module": {"exit 0", "read the scriptc build"},
		"crashes":   {"echo x >> ran; kill -SEGV $$", "segmentation fault"},
	} {
		dir := t.TempDir()
		var output bytes.Buffer
		_, err := build(t.Context(), fakeCompiler(t, test.body), "pack", dir, names, &output)
		if err == nil || !strings.Contains(err.Error(), test.want) || strings.Contains(err.Error(), "SC2") {
			t.Errorf("%s: got %v, want %q", name, err, test.want)
		}
		if ran, _ := os.ReadFile(filepath.Join(dir, "ran")); name == "crashes" && strings.Count(string(ran), "x") != attempts {
			t.Errorf("the crashing compiler ran %d times, want %d", strings.Count(string(ran), "x"), attempts)
		}
	}
}

// TestCrashed checks that only a program a signal ended counts as crashed,
// and not one that a canceled build killed.
func TestCrashed(t *testing.T) {
	// End one program by a signal and one by its exit code.
	killed := exec.Command(fakeCompiler(t, "kill -SEGV $$")).Run()
	exited := exec.Command(fakeCompiler(t, "exit 1")).Run()
	if !crashed(t.Context(), killed) || crashed(t.Context(), exited) || crashed(t.Context(), nil) {
		t.Errorf("crashed: killed %v, exited %v, ran %v", crashed(t.Context(), killed), crashed(t.Context(), exited), crashed(t.Context(), nil))
	}

	// A canceled build kills its program.
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if crashed(canceled, killed) {
		t.Error("a canceled build counts as a crash")
	}
}

// TestFinishKeepsModule checks that a module that cannot be optimized is
// returned as it is, with the reason printed.
func TestFinishKeepsModule(t *testing.T) {
	broken := []byte("not a module")
	var output bytes.Buffer
	compiled, symbols := finish(t.Context(), broken, &output)
	if !bytes.Equal(compiled, broken) || symbols != nil {
		t.Errorf("got %q with symbols %q, want the module unchanged", compiled, symbols)
	}
	if !strings.Contains(output.String(), "not optimized") {
		t.Errorf("printed %q, want why it is not optimized", output.String())
	}
}
