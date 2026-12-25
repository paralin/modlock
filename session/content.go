package session

import (
	"io/fs"
	"os"
	"path"
	"strconv"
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

// ContentStamp identifies the files ReadContent would read of the mods built at
// mods, by name, size and time, without reading them. A new build changes it.
func ContentStamp(mods []string) (string, error) {
	var stamp strings.Builder
	for _, dir := range mods {
		// Describe each of the mod's files.
		built := os.DirFS(dir)
		names, err := contentNames(built)
		if err != nil {
			return "", err
		}
		for _, name := range names {
			info, err := fs.Stat(built, name)
			if err != nil {
				return "", errors.Wrap(err, "read the mod's content")
			}
			stamp.WriteString(strconv.Quote(name) + " " + strconv.FormatInt(info.Size(), 10) + " " +
				strconv.FormatInt(info.ModTime().UnixNano(), 10) + "\n")
		}
		stamp.WriteString("\n")
	}
	return stamp.String(), nil
}

// addContent adds the content addon of the mod built at dir to files.
func addContent(files fstest.MapFS, dir string) error {
	// List the addon's files.
	built := os.DirFS(dir)
	names, err := contentNames(built)
	if err != nil {
		return err
	}

	// Read each one.
	for _, name := range names {
		data, err := fs.ReadFile(built, name)
		if err != nil {
			return errors.Wrap(err, "read the mod's content")
		}
		files[name] = &fstest.MapFile{Data: data, Mode: 0o644}
	}
	return nil
}

// contentNames lists the files of the built mod's content addon and its map
// archives.
func contentNames(built fs.FS) ([]string, error) {
	// Walk each addon directory the mod built, listing its regular files.
	var names []string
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
			names = append(names, name)
			return nil
		})
		if err != nil {
			return nil, errors.Wrap(err, "read the mod's content")
		}
	}

	// Add the archive of each map the mod ships.
	archives, _ := fs.Glob(built, path.Join(check.MapsDir, "*.vpk"))
	return append(names, archives...), nil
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
