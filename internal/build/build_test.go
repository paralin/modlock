package build

import (
	"path/filepath"
	"testing"
)

// TestArchivesFollowTheInstall finds the install that DEADLOCK_DIR names.
func TestArchivesFollowTheInstall(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DEADLOCK_DIR", dir)
	got, err := GameDir()
	if err != nil || filepath.Join(got, "game", "citadel") != filepath.Join(dir, "game", "citadel") {
		t.Errorf("the install is in %q, %v, want %q", got, err, dir)
	}
}

// TestNoInstall names no install and reads no stock file without a game.
func TestNoInstall(t *testing.T) {
	t.Setenv("DEADLOCK_DIR", "")
	home := t.TempDir()
	for _, name := range []string{"HOME", "XDG_DATA_HOME", "ProgramFiles", "ProgramFiles(x86)"} {
		t.Setenv(name, home)
	}
	if got, err := GameDir(); err == nil {
		t.Skipf("this computer has a game in %s", got)
	}
	if StockFiles() != nil {
		t.Error("a computer without the game has stock files")
	}
}
