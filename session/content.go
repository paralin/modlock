package session

import (
	"io/fs"
	"os"
	"path"
	"strings"
	"testing/fstest"

	"github.com/paralin/modlock/check"
	"github.com/pkg/errors"
)

// ReadContent returns the content addons of the mods built at mods: their
// compiled Panorama content and assets, each already under its addon's name,
// and the archive of each map a mod ships, as maps/<map>.vpk. It refuses a
// file check.ContentName refuses, as a guest does, so a mod that would fail
// on a guest fails on its host first.
func ReadContent(mods []string) (fstest.MapFS, error) {
	files := fstest.MapFS{}
	for _, mod := range mods {
		if err := addContent(files, mod); err != nil {
			return nil, err
		}
	}
	for name := range files {
		if _, err := check.ContentName(name); err != nil {
			return nil, errors.Wrap(err, "read the mod's content")
		}
	}
	return files, nil
}

// addContent adds the content addon of the mod built at dir to files.
func addContent(files fstest.MapFS, dir string) error {
	// Walk each addon directory the mod built, copying its regular files.
	built := os.DirFS(dir)
	for _, kind := range check.AddonDirs() {
		err := fs.WalkDir(built, kind, func(name string, entry fs.DirEntry, err error) error {
			// Skip a missing addon directory, anything but a regular file,
			// and the played map's files, which the archives below cover.
			switch {
			case name == kind && errors.Is(err, fs.ErrNotExist):
				return nil
			case err != nil || !entry.Type().IsRegular() || check.MapArchive(name):
				return err
			}

			// Copy the file's content.
			data, err := fs.ReadFile(built, name)
			if err != nil {
				return err
			}
			files[name] = &fstest.MapFile{Data: data, Mode: 0o644}
			return nil
		})
		if err != nil {
			return errors.Wrap(err, "read the mod's content")
		}
	}
	archives, _ := fs.Glob(built, path.Join(check.MapsDir, "*.vpk"))
	for _, name := range archives {
		data, err := fs.ReadFile(built, name)
		if err != nil {
			return errors.Wrap(err, "read the mod's map")
		}
		files[name] = &fstest.MapFile{Data: data, Mode: 0o644}
	}
	return nil
}

// ContentAddons returns the content addon of each mod whose layouts content
// carries, by mod: the directory under panorama/layout/ named for the mod's
// slug and the digest of its content. Content built from one build of each mod
// names one addon per mod.
func ContentAddons(content fstest.MapFS) map[string]string {
	addons := make(map[string]string)
	layouts := path.Join(check.ContentDir, "layout") + "/"
	for name := range content {
		rest, ok := strings.CutPrefix(name, layouts)
		if !ok {
			continue
		}
		addon, _, _ := strings.Cut(rest, "/")
		if slug, ok := check.AddonSlug(addon); ok {
			addons[slug] = addon
		}
	}
	return addons
}
