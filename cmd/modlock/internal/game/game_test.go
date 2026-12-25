package game

import (
	"path/filepath"
	"testing"
)

// TestArchivesFollowTheInstall finds the archives under the install that
// DEADLOCK_DIR names.
func TestArchivesFollowTheInstall(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DEADLOCK_DIR", dir)
	want := filepath.Join(dir, "game", "citadel")
	if got, err := Archives(); err != nil || got != want {
		t.Errorf("the archives are in %q, %v, want %q", got, err, want)
	}
}

// TestNoInstall names no archives and reads no stock file without a game.
func TestNoInstall(t *testing.T) {
	t.Setenv("DEADLOCK_DIR", "")
	home := t.TempDir()
	for _, name := range []string{"HOME", "XDG_DATA_HOME", "ProgramFiles", "ProgramFiles(x86)"} {
		t.Setenv(name, home)
	}
	if got, err := Archives(); err == nil {
		t.Skipf("this computer has a game in %s", got)
	}
	if Stock() != nil {
		t.Error("a computer without the game has stock files")
	}
}
