package python

import (
	"io/fs"
	"os/exec"
	"testing"
)

// TestLibrary runs the library's Python tests in the version its mods run.
func TestLibrary(t *testing.T) {
	// The library's type aliases need the version its mods run.
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not installed")
	}
	if exec.CommandContext(t.Context(), python, "-c", "import sys; sys.exit(sys.version_info < (3, 14))").Run() != nil {
		t.Skip("python3 is older than 3.14")
	}

	// Run every test module, leaving no bytecode in the embedded tree.
	for _, args := range [][]string{
		{"-B", "-m", "unittest", "discover", "-s", "test", "-p", "*_test.py"},
		{"-B", "-m", "unittest", "test_fields"},
	} {
		output, err := exec.CommandContext(t.Context(), python, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s", err, output)
		}
	}
}

// TestLibraryFiles embeds each module a mod imports, and no test.
func TestLibraryFiles(t *testing.T) {
	// Read each module by the path a project installs it at.
	names := []string{"__init__", "console", "entities", "hero_table", "heroes", "hud", "rules", "theme", "ui", "wire"}
	for _, name := range names {
		if data, err := fs.ReadFile(Library, "modlock/"+name+".py"); err != nil || len(data) == 0 {
			t.Errorf("modlock/%s.py: %d bytes, %v", name, len(data), err)
		}
	}

	// Find those modules and the bridge's stub alone.
	found, err := fs.Glob(Library, "*/*")
	if err != nil || len(found) != len(names) {
		t.Errorf("the library holds %v, %v, want %d modules", found, err, len(names))
	}
	if _, err := fs.Stat(Library, "_modlock.pyi"); err != nil {
		t.Error(err)
	}
}
