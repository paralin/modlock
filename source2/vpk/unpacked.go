package vpk

import (
	"io/fs"
	"path"
	"sync"
	"testing/fstest"
)

// Unpacked returns tree with each single-file archive named *.vpk shown as a
// directory of the same name holding the archive's files. Importing the
// result stores each file on its own, so a file a new version leaves unchanged
// stores as the same blocks. A file that is not a single-file archive, such as
// a split archive's directory, stays a file. Unpacked reads each archive whole
// the first time it is asked about and keeps its files for the returned
// tree's lifetime; an archive nested in another stays a file.
func Unpacked(tree fs.FS) fs.FS {
	return &unpacked{tree: tree, archives: make(map[string]fs.FS)}
}

// unpacked is the tree Unpacked returns.
type unpacked struct {
	// tree is the tree holding the archives.
	tree fs.FS

	// mtx guards archives.
	mtx sync.Mutex
	// archives maps each path read as an archive to its files, or to nil when
	// the path holds no single-file archive.
	archives map[string]fs.FS
}

// Open opens name, inside an archive when a parent of name is one.
func (u *unpacked) Open(name string) (fs.File, error) {
	tree, inner, _, err := u.resolve("open", name)
	if err != nil {
		return nil, err
	}
	return tree.Open(inner)
}

// Stat describes name, showing an archive as a directory.
func (u *unpacked) Stat(name string) (fs.FileInfo, error) {
	tree, inner, inArchive, err := u.resolve("stat", name)
	if err != nil {
		return nil, err
	}
	if inArchive && inner == "." {
		return unpackedInfo(path.Base(name)), nil
	}
	return fs.Stat(tree, inner)
}

// ReadFile reads the file name, inside an archive when a parent of name is
// one.
func (u *unpacked) ReadFile(name string) ([]byte, error) {
	tree, inner, _, err := u.resolve("readfile", name)
	if err != nil {
		return nil, err
	}
	return fs.ReadFile(tree, inner)
}

// ReadDir lists the directory name, showing each archive in it as a
// directory.
func (u *unpacked) ReadDir(name string) ([]fs.DirEntry, error) {
	// List an archive's directory from its files.
	tree, inner, inArchive, err := u.resolve("readdir", name)
	if err != nil {
		return nil, err
	}
	entries, err := fs.ReadDir(tree, inner)
	if err != nil || inArchive {
		return entries, err
	}

	// Replace each archive file with its directory.
	for i, entry := range entries {
		if entry.Type().IsRegular() && u.archive(path.Join(name, entry.Name())) != nil {
			entries[i] = unpackedInfo(entry.Name())
		}
	}
	return entries, nil
}

// resolve returns the tree holding name, name's path in it, and whether that
// tree is an archive's files: those of the archive at name or its nearest
// archive parent, else tree itself. It refuses an invalid name as op's error.
func (u *unpacked) resolve(op, name string) (fs.FS, string, bool, error) {
	// Refuse a name that is not a clean path.
	if !fs.ValidPath(name) {
		return nil, "", false, &fs.PathError{Op: op, Path: name, Err: fs.ErrInvalid}
	}

	// Look for an archive at each parent, then at name itself.
	for end := range len(name) + 1 {
		if end != len(name) && name[end] != '/' {
			continue
		}
		if files := u.archive(name[:end]); files != nil {
			return files, path.Join(".", name[end:]), true, nil
		}
	}
	return u.tree, name, false, nil
}

// archive returns the files of the single-file archive at name, or nil when
// name holds none. A file that cannot be read is no archive; reading it
// through the tree then reports the error.
func (u *unpacked) archive(name string) fs.FS {
	// Read each path once.
	if !isArchive(name) {
		return nil
	}
	u.mtx.Lock()
	defer u.mtx.Unlock()
	if files, ok := u.archives[name]; ok {
		return files
	}
	u.archives[name] = nil

	// Read the archive's files from a regular file.
	if stored, err := fs.Stat(u.tree, name); err != nil || !stored.Mode().IsRegular() {
		return nil
	}
	data, err := fs.ReadFile(u.tree, name)
	if err != nil {
		return nil
	}
	members, err := Files(data)
	if err != nil {
		return nil
	}

	// Keep them in a tree of their own. fstest.MapFS is the standard
	// library's read-only tree of in-memory files.
	files := make(fstest.MapFS, len(members))
	for file, body := range members {
		files[file] = &fstest.MapFile{Data: body, Mode: 0o644}
	}
	u.archives[name] = files
	return files
}

// unpackedInfo describes an archive as a directory, with the mode
// fstest.MapFS gives the directories inside it.
func unpackedInfo(name string) info { return info{name: name, mode: fs.ModeDir | 0o555} }

// _ is a type assertion
var (
	_ fs.StatFS     = (*unpacked)(nil)
	_ fs.ReadDirFS  = (*unpacked)(nil)
	_ fs.ReadFileFS = (*unpacked)(nil)
)
