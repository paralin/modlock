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

// TestLibrary runs test_ui.py, which checks what modlock.ui sends the host, and
// test_fields.py, which checks what the library reads and writes in fields.
func TestLibrary(t *testing.T) {
	// The library needs the Python that mods run on, or a newer one.
	const version = "import sys; sys.exit(sys.version_info < (3, 14))"
	if err := exec.Command("python3", "-c", version).Run(); err != nil {
		t.Skipf("python3 is missing or older than 3.14: %v", err)
	}

	// Each stands in for the runtime's bridge, so each runs by itself. Leave no
	// bytecode beside the library.
	for _, name := range []string{"test_ui", "test_fields", "test_seat"} {
		t.Run(name, func(t *testing.T) {
			out, err := exec.Command("python3", "-B", "-m", "unittest", name).CombinedOutput()
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
		})
	}
}
