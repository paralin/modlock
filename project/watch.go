package project

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/pkg/errors"
)

// settle is how long the sources stay unchanged before Watch reports them;
// an editor's save writes several events.
const settle = 150 * time.Millisecond

// Watch calls changed after the project's sources change, once per burst of
// changes, until ctx ends. It skips the build directory, the installed
// library, hidden directories and log files.
func (p *Project) Watch(ctx context.Context, changed func()) error {
	// Watch every source directory; fsnotify watches one level each.
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return errors.Wrap(err, "watch the project")
	}
	defer watcher.Close()
	add := func(root string) error {
		return filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || !entry.IsDir() {
				return err
			}
			if p.skip(path) {
				return filepath.SkipDir
			}
			return watcher.Add(path)
		})
	}
	if err := add(p.Dir); err != nil {
		return errors.Wrap(err, "watch the project")
	}

	// Report each burst once it settles.
	timer := time.NewTimer(settle)
	timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return context.Canceled
		case err := <-watcher.Errors:
			return errors.Wrap(err, "watch the project")
		case event := <-watcher.Events:
			if p.skip(event.Name) {
				continue
			}
			if event.Has(fsnotify.Create) {
				_ = add(event.Name)
			}
			timer.Reset(settle)
		case <-timer.C:
			changed()
		}
	}
}

// skip reports whether path is outside the sources: the build directory, the
// installed packages, a log file, or within a hidden file or directory. A log
// written into the project would otherwise rebuild the mod on every line.
func (p *Project) skip(path string) bool {
	relative, err := filepath.Rel(p.Dir, path)
	if err != nil || relative == "." {
		return false
	}
	if filepath.Ext(path) == ".log" {
		return true
	}
	parts := strings.Split(relative, string(filepath.Separator))
	return parts[0] == BuildDir || parts[0] == "node_modules" || slices.ContainsFunc(parts, func(part string) bool {
		return strings.HasPrefix(part, ".")
	})
}

// Fingerprint hashes the built mod: every file's path and content in Output,
// leaving out logs and hidden staging files, which change without the mod
// changing. Two builds with the same fingerprint run the same mod, so a watch
// that rebuilt for a save outside the mod's inputs, such as a note in the
// project, need not reload it.
func (p *Project) Fingerprint() ([sha256.Size]byte, error) {
	var sum [sha256.Size]byte
	hash := sha256.New()
	built := os.DirFS(p.Output())
	err := fs.WalkDir(built, ".", func(name string, entry fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case name != "." && strings.HasPrefix(entry.Name(), "."):
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		case !entry.Type().IsRegular() || path.Ext(name) == ".log":
			return nil
		}

		// Length-prefix the path so no two layouts hash alike.
		file, err := built.Open(name)
		if err != nil {
			return err
		}
		defer file.Close()
		_ = binary.Write(hash, binary.LittleEndian, uint64(len(name)))
		_, _ = io.WriteString(hash, name)
		info, err := entry.Info()
		if err != nil {
			return err
		}
		_ = binary.Write(hash, binary.LittleEndian, uint64(info.Size()))
		_, err = io.Copy(hash, file)
		return err
	})
	if err != nil {
		return sum, errors.Wrap(err, "fingerprint the built mod")
	}
	hash.Sum(sum[:0])
	return sum, nil
}
