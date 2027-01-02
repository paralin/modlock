package server

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/cmd/modlock/internal/output/outputtest"
)

// TestWarnForeignGameinfo warns once with the foreign entries in gameinfo.gi,
// and says nothing for a clean or unreadable file.
func TestWarnForeignGameinfo(t *testing.T) {
	gameDir := t.TempDir()
	info := filepath.Join(gameDir, "game", "citadel", "gameinfo.gi")
	if err := os.MkdirAll(filepath.Dir(info), 0o755); err != nil {
		t.Fatal(err)
	}
	const foreign = "\"GameInfo\" { FileSystem { SearchPaths {\n// HYPERLINE PANORAMA BEGIN\nGame citadel/hyperline/ab\n// HYPERLINE PANORAMA END\nGame citadel/addons\n} } }\n"
	if err := os.WriteFile(info, []byte(foreign), 0o644); err != nil {
		t.Fatal(err)
	}

	s := &start{out: &output.Printer{}}
	printed, _ := outputtest.Capture(t, func() (string, error) {
		s.warnForeignGameinfo(gameDir)
		return "", nil
	})
	want := "  ! gameinfo.gi also has entries from other mod tools (HYPERLINE PANORAMA, citadel/addons); Modlock puts its block ahead of them and leaves them in place\n"
	if printed != want {
		t.Fatalf("printed %q, want %q", printed, want)
	}

	// A clean file says nothing.
	if err := os.WriteFile(info, []byte("\"GameInfo\" { FileSystem { SearchPaths { Game citadel } } }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	printed, _ = outputtest.Capture(t, func() (string, error) {
		s.warnForeignGameinfo(gameDir)
		return "", nil
	})
	if printed != "" {
		t.Fatalf("clean file printed %q", printed)
	}

	// A missing file says nothing either.
	if err := os.Remove(info); err != nil {
		t.Fatal(err)
	}
	printed, _ = outputtest.Capture(t, func() (string, error) {
		s.warnForeignGameinfo(gameDir)
		return "", nil
	})
	if printed != "" {
		t.Fatalf("missing file printed %q", printed)
	}
}
