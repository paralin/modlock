package python

import (
	"io/fs"
	"os/exec"
	"path"
	"regexp"
	"strings"
	"testing"
)

// imported matches a module that a module of the library imports by its place
// beside it: the dots that climb to a package, then the module's name.
var imported = regexp.MustCompile(`(?m)^from (\.+)([\w.]+) import`)

// TestLibraryHoldsItsModules checks that the embedded library holds every
// module one of its modules imports, so a mod's build misses none.
func TestLibraryHoldsItsModules(t *testing.T) {
	// Walk every embedded module and check its relative imports.
	checked := 0
	err := fs.WalkDir(Library, ".", func(name string, entry fs.DirEntry, err error) error {
		// Read each module.
		if err != nil || entry.IsDir() {
			return err
		}
		source, err := fs.ReadFile(Library, name)
		if err != nil {
			return err
		}

		// Resolve what it imports, one directory up for each dot after the
		// first.
		for _, match := range imported.FindAllStringSubmatch(string(source), -1) {
			checked++
			from := path.Join(path.Dir(name), strings.Repeat("../", len(match[1])-1))
			module := path.Join(from, strings.ReplaceAll(match[2], ".", "/"))
			_, file := fs.Stat(Library, module+".py")
			_, pkg := fs.Stat(Library, module+"/__init__.py")
			if file != nil && pkg != nil {
				t.Errorf("%s imports %s, which the library does not hold", name, module)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked == 0 {
		t.Error("no module of the library imports another")
	}
}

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
