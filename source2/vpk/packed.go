package vpk

import (
	"io"
	"io/fs"
	"path"
	"strings"
)

// Packed returns tree with each directory named *.vpk shown as the archive
// Write packs from its files, the inverse of Unpacked. Its size comes from the
// files' sizes alone; opening it starts packing, and reading it streams the
// archive as Write produces it.
func Packed(tree fs.FS) fs.FS { return packed{tree: tree} }

// packed is the tree Packed returns.
type packed struct {
	// tree is the tree holding the archives' directories.
	tree fs.FS
}

// Open opens name, packing it when it is an archive's directory.
func (p packed) Open(name string) (fs.File, error) {
	// Open anything but an archive's directory as it is.
	described, archive, err := p.describe(name)
	if err != nil {
		return nil, err
	}
	if !archive {
		return p.tree.Open(name)
	}

	// Pack the directory into a pipe the file reads; closing the file stops
	// the packing.
	files, err := fs.Sub(p.tree, name)
	if err != nil {
		return nil, err
	}
	read, write := io.Pipe()
	go func() { write.CloseWithError(Write(write, files)) }()
	return packing{PipeReader: read, info: described}, nil
}

// Stat describes name, showing an archive's directory as its archive.
func (p packed) Stat(name string) (fs.FileInfo, error) {
	described, _, err := p.describe(name)
	return described, err
}

// ReadDir lists the directory name, showing each archive's directory in it
// as its archive.
func (p packed) ReadDir(name string) ([]fs.DirEntry, error) {
	entries, err := fs.ReadDir(p.tree, name)
	if err != nil {
		return nil, err
	}
	for i, entry := range entries {
		if entry.IsDir() && isArchive(entry.Name()) {
			entries[i] = packedEntry{info: packedInfo(entry.Name(), 0), tree: p, path: path.Join(name, entry.Name())}
		}
	}
	return entries, nil
}

// describe describes name and reports whether it is an archive's directory,
// which it sizes from its files' sizes.
func (p packed) describe(name string) (fs.FileInfo, bool, error) {
	// Describe anything but an archive's directory as it is.
	stored, err := fs.Stat(p.tree, name)
	if err != nil || !stored.IsDir() || !isArchive(name) {
		return stored, false, err
	}

	// Size the archive.
	files, err := fs.Sub(p.tree, name)
	if err != nil {
		return nil, true, err
	}
	size, err := Size(files)
	if err != nil {
		return nil, true, &fs.PathError{Op: "stat", Path: name, Err: err}
	}
	return packedInfo(path.Base(name), size), true, nil
}

// packedInfo describes an archive's directory as the archive file.
func packedInfo(name string, size int64) info { return info{name: name, size: size, mode: 0o644} }

// isArchive reports whether name is an archive's.
func isArchive(name string) bool { return strings.HasSuffix(name, ".vpk") }

// packedEntry lists an archive's directory as its archive, sizing it only
// when asked.
type packedEntry struct {
	info
	// tree is the tree listing the archive.
	tree packed
	// path is the directory's path in tree.
	path string
}

// Info sizes the archive.
func (e packedEntry) Info() (fs.FileInfo, error) { return e.tree.Stat(e.path) }

// packing is an open archive, read as Write packs it. Closing it stops the
// packing.
type packing struct {
	*io.PipeReader
	// info describes the archive.
	info fs.FileInfo
}

// Stat describes the archive.
func (f packing) Stat() (fs.FileInfo, error) { return f.info, nil }

// _ is a type assertion
var (
	_ fs.StatFS    = packed{}
	_ fs.ReadDirFS = packed{}
	_ fs.File      = packing{}
)
