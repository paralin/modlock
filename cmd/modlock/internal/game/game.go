// Package game finds the installed game's files.
package game

import (
	"os"
	"path/filepath"
	"sync"

	"github.com/paralin/modlock/session"
	"github.com/paralin/modlock/source2/vpk"
)

// Dir returns the Deadlock install directory: DEADLOCK_DIR, or the one in the
// Steam libraries.
func Dir() (string, error) {
	if dir := os.Getenv("DEADLOCK_DIR"); dir != "" {
		return dir, nil
	}
	steam, err := session.FindSteam()
	if err != nil {
		return "", err
	}
	return steam.Deadlock()
}

// Archives returns the installed game's directory of archives.
func Archives() (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return ArchivesIn(dir), nil
}

// ArchivesIn returns the directory of archives of the game installed at dir.
func ArchivesIn(dir string) string {
	return filepath.Join(dir, "game", "citadel")
}

// Stock returns a reader of the installed game's archive, or nil when no
// Deadlock install is found. The archive opens once per process.
var Stock = sync.OnceValue(func() func(name string) ([]byte, error) {
	// Find the install and open its archive.
	dir, err := Archives()
	if err != nil {
		return nil
	}
	archive, err := vpk.OpenArchive(filepath.Join(dir, "pak01_dir.vpk"))
	if err != nil {
		return nil
	}
	return archive.ReadFile
})
