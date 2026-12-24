package luau

import (
	"io/fs"
	"path"
	"strings"
	"testing"
)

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
