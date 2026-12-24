package luau

import (
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"testing"
)

// TestConformance runs the interface module on test/host.luau in Luau's own
// command line, and checks what it sends.
func TestConformance(t *testing.T) {
	// Fetch the command line of the release the library is checked with.
	luau, err := tool(t.Context(), "luau-cli", "luau")
	if err != nil {
		t.Skip(err)
	}

	// Install the library beside the test, which gives it the host the runtime
	// passes its main module, and reads the schema that module fills.
	dir := t.TempDir()
	for _, tree := range []struct{ from, to string }{{"modlock", ".modlock/modlock"}, {"test", "."}} {
		if err := os.CopyFS(filepath.Join(dir, tree.to), os.DirFS(tree.from)); err != nil {
			t.Fatal(err)
		}
	}
	main := filepath.Join(dir, ".modlock/modlock/init.luau")
	data, err := os.ReadFile(main)
	if err != nil {
		t.Fatal(err)
	}
	bridged := strings.NewReplacer(
		"local host = ...\n", "local host: any = require(\"@host\")\n",
		"local schema: wire.Schema = {}\n", "local schema: wire.Schema = host.schema\n",
	).Replace(string(data))
	config := `{"languageMode": "strict", "aliases": {"modlock": "./.modlock/modlock", "host": "./host"}}`
	for name, text := range map[string]string{main: bridged, filepath.Join(dir, ".luaurc"): config} {
		if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Run it.
	run := exec.CommandContext(t.Context(), luau, "run.luau")
	run.Dir = dir
	if output, err := run.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
}

// TestLibraryFiles embeds each module a mod requires, in strict mode, and
// each library module those modules require in turn.
func TestLibraryFiles(t *testing.T) {
	// List the modules a mod may require.
	names := []string{"console", "entities", "hud", "init", "rules", "theme", "ui", "wire"}
	found, err := fs.Glob(Library, "modlock/*.luau")
	if err != nil || len(found) != len(names) {
		t.Fatalf("the library holds %v, %v, want %d modules", found, err, len(names))
	}

	// Check each module's mode and what it requires.
	for i, file := range found {
		if want := "modlock/" + names[i] + ".luau"; file != want {
			t.Fatalf("module %d is %s, want %s", i, file, want)
		}
		data, err := fs.ReadFile(Library, file)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(string(data), "--!strict\n") {
			t.Errorf("%s is not strict", file)
		}
		for line := range strings.Lines(string(data)) {
			_, call, ok := strings.Cut(line, " = require(\"")
			if !ok || strings.HasPrefix(line, "--") {
				continue
			}
			spec, _, _ := strings.Cut(call, "\"")
			module := strings.TrimPrefix(strings.TrimPrefix(spec, "@self/"), "@modlock")
			if module = strings.Trim(module, "/"); module == "" {
				module = "init"
			}
			if _, err := fs.Stat(Library, path.Join("modlock", module+".luau")); err != nil {
				t.Errorf("%s requires %s: %v", file, spec, err)
			}
		}
	}
}
