package luau

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

// required matches a module of the library that a module requires.
var required = regexp.MustCompile(`require\("@modlock/([\w/]+)"\)`)

// TestLibraryHoldsItsModules checks that the embedded library holds every
// module one of its modules requires, so a mod's build misses none.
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

		// Find what it requires, passing over the examples in its comments.
		for line := range strings.Lines(string(source)) {
			match := required.FindStringSubmatch(line)
			if match == nil || strings.HasPrefix(line, "--") {
				continue
			}
			checked++
			if _, err := fs.Stat(Library, "modlock/"+match[1]+".luau"); err != nil {
				t.Errorf("%s requires @modlock/%s, which the library does not hold", name, match[1])
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked == 0 {
		t.Error("no module of the library requires another")
	}
}
