package files

import (
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

// TestMod reads the build's file until the mod writes its own over it, and
// keeps a refused write from changing either.
func TestMod(t *testing.T) {
	// The build's file answers before the first write.
	mod := &Mod{
		Written: filepath.Join(t.TempDir(), "written"),
		Data:    fstest.MapFS{"maps/arena.json": {Data: []byte("shipped")}},
	}
	read := func(name, want string, found bool) {
		t.Helper()
		if text, ok, err := mod.Read(name); err != nil || ok != found || text != want {
			t.Fatalf("Read(%s) = %q, %v, %v, want %q, %v", name, text, ok, err, want, found)
		}
	}
	read("maps/arena.json", "shipped", true)
	read("missing", "", false)

	// A file beside no directory keeps its own text.
	if err := mod.Write("top", "kept"); err != nil {
		t.Fatal(err)
	}
	read("top", "kept", true)

	// A write replaces it, and a write replaces a write within the quota.
	for _, text := range []string{strings.Repeat("a", Quota-len("kept")), "written"} {
		if err := mod.Write("maps/arena.json", text); err != nil {
			t.Fatal(err)
		}
		read("maps/arena.json", text, true)
	}

	// A write past the quota that the other files leave is refused.
	if err := mod.Write("big", strings.Repeat("a", Quota)); err == nil {
		t.Fatal("a write past the quota was kept")
	}
	read("big", "", false)

	// A host without a directory reads the build's files and refuses writes.
	mod.Written = ""
	read("maps/arena.json", "shipped", true)
	if err := mod.Write("a", "b"); err == nil {
		t.Fatal("a host that keeps no files took a write")
	}
}

// TestName accepts plain relative paths and refuses every name that could
// leave the directory on some platform, in reads and writes too.
func TestName(t *testing.T) {
	for _, name := range []string{"a", "a/b.json", "with space", ".hidden"} {
		if err := Name(name); err != nil {
			t.Errorf("Name(%q) = %v", name, err)
		}
	}
	mod := &Mod{Written: t.TempDir()}
	for _, name := range []string{"", ".", "..", "/a", "a/", "a//b", "a/../b", "a\\b", "C:a", "a\nb"} {
		if Name(name) == nil {
			t.Errorf("Name(%q) accepted", name)
		}
		if _, _, err := mod.Read(name); err == nil {
			t.Errorf("Read(%q) accepted", name)
		}
		if mod.Write(name, "x") == nil {
			t.Errorf("Write(%q) accepted", name)
		}
	}
}
