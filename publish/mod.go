package publish

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"

	"github.com/paralin/modlock/check"
	"github.com/paralin/modlock/src/wasm"
	"github.com/pkg/errors"
)

// Mod is a checked built mod.
type Mod struct {
	// Dir is the built mod's directory.
	Dir string
	// Manifest is its mod.json.
	Manifest *wasm.Manifest
	// Notes say what the release changed, for providers that show them.
	Notes string
	// Prerelease publishes to Hyperline for the mod's testers only, in its
	// Prerelease games, and leaves its games on their release.
	Prerelease bool
}

// Files lists the files a release holds: the manifest, the entry, and the map
// files, client content, data and native client modules the mod ships, if
// any. Other files in the
// directory, such as a session's log, stay out.
func (m *Mod) Files() ([]string, error) {
	// Every release holds the manifest and its entry.
	files := []string{check.ManifestFile, m.Manifest.GetEntry()}

	// Add the map files the build shipped: every map archive, including the
	// maps a Panorama scene panel draws, and the played map's collision.
	maps, err := fs.Glob(os.DirFS(m.Dir), path.Join(check.MapsDir, "*.vpk"))
	if err != nil {
		return nil, errors.Wrap(err, "list the shipped maps")
	}
	files = append(files, maps...)
	if name := m.Manifest.GetMap(); name != "" {
		collision := path.Join(check.MapsDir, name+".bsp")
		if _, err := os.Stat(filepath.Join(m.Dir, filepath.FromSlash(collision))); err == nil {
			files = append(files, collision)
		}
	}

	// Add the client content and the shipped directories.
	for _, dir := range append(check.AddonDirs(), check.ShippedDirs...) {
		err := fs.WalkDir(os.DirFS(m.Dir), dir, func(name string, entry fs.DirEntry, err error) error {
			switch {
			case name == dir && errors.Is(err, fs.ErrNotExist):
				return nil
			case err != nil:
				return err
			case entry.Type().IsRegular():
				files = append(files, name)
			}
			return nil
		})
		if err != nil {
			return nil, errors.Wrap(err, "list the shipped files")
		}
	}
	return files, nil
}

// SymbolFiles lists private debug symbol sidecars present in the built mod
// directory (JS source maps and WASM function-name maps). These are excluded
// from player archives and uploaded only to publishing providers that store
// them privately for the mod's developers.
func (m *Mod) SymbolFiles() []string {
	var files []string
	for _, name := range []string{"mod.js.map", "mod.wasm.symbols.json"} {
		if _, err := os.Stat(filepath.Join(m.Dir, name)); err == nil {
			files = append(files, name)
		}
	}
	return files
}
