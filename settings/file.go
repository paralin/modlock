package settings

import (
	"io/fs"
	"os"
	"path/filepath"
	"strconv"

	"github.com/paralin/modlock/internal/fsutil"
	"github.com/paralin/modlock/src/wasm/settings"
	"github.com/pkg/errors"
)

// File keeps players' settings in memory and, given a path, in a JSON file of
// settings.StoredSettings, the same file modlock-host keeps. It reads the file
// when opened and rewrites it on each change. A File is not safe for
// concurrent use.
type File struct {
	// path is the file, or empty to keep values in memory only.
	path string
	// stored holds every kept value.
	stored *settings.StoredSettings
}

// Open reads the settings file at path, or starts empty when path is empty
// or the file does not exist. It always returns a File to use, and an error
// that says what happened to a file it could not use.
//
//   - A file that does not decode moves to a name ending in .unreadable, so
//     the first Store does not replace the only copy of a player's settings.
//   - A file that cannot be read stays where it is, since another program may
//     only be holding it. The File then keeps values in memory only, as it
//     does when a file that does not decode cannot be moved.
func Open(path string) (*File, error) {
	// Start empty without a file.
	f := &File{path: path, stored: &settings.StoredSettings{}}
	if path == "" {
		return f, nil
	}

	// Read the file, leaving one that cannot be read alone.
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		f.path = ""
		return f, errors.Wrap(err, "left the file alone and will not save")
	}
	if err = f.stored.UnmarshalJSON(data); err == nil {
		return f, nil
	}

	// Move aside a file that does not decode.
	f.stored = &settings.StoredSettings{}
	aside, moveErr := setAside(path)
	if moveErr != nil {
		f.path = ""
		return f, errors.Wrapf(err, "will not save, since %s does not decode and cannot be moved (%v)", path, moveErr)
	}
	return f, errors.Wrapf(err, "%s does not decode and is now %s", path, aside)
}

// setAside renames the file at path to path.unreadable, or to the first of
// path.unreadable.2, path.unreadable.3 and so on that is free, since an
// earlier one may hold the only good copy. It returns the new name.
func setAside(path string) (string, error) {
	aside := path + ".unreadable"
	for number := 2; ; number++ {
		// Take the first name that nothing has.
		_, err := os.Lstat(aside)
		if errors.Is(err, fs.ErrNotExist) {
			return aside, fsutil.Rename(path, aside)
		}
		if err != nil {
			return "", err
		}
		aside = path + ".unreadable." + strconv.Itoa(number)
	}
}

// Value returns the value the player chose for the mod's setting and whether
// one is kept.
func (f *File) Value(mod string, steamID uint64, key string) (string, bool) {
	if value := f.find(mod, steamID, key); value != nil {
		return value.GetValue(), true
	}
	return "", false
}

// Store keeps the player's new value of the mod's setting and rewrites the
// file. The value stays in memory when the file cannot be written.
func (f *File) Store(mod string, steamID uint64, key, value string) error {
	// Replace the player's earlier value, or add the first.
	found := f.find(mod, steamID, key)
	if found == nil {
		found = &settings.StoredSetting{Mod: mod, SteamId: steamID, Key: key}
		f.stored.Values = append(f.stored.Values, found)
	}
	found.Value = value

	// Rewrite the file whole.
	if f.path == "" {
		return nil
	}
	data, err := f.stored.MarshalJSON()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(f.path), 0o755); err != nil {
		return err
	}
	return fsutil.WriteFile(f.path, data, 0o644)
}

// find returns the kept value of the mod's setting for the player, or nil.
func (f *File) find(mod string, steamID uint64, key string) *settings.StoredSetting {
	for _, value := range f.stored.GetValues() {
		if value.GetMod() == mod && value.GetSteamId() == steamID && value.GetKey() == key {
			return value
		}
	}
	return nil
}
