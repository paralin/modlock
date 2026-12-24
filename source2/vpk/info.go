package vpk

import (
	"io/fs"
	"time"
)

// info describes an archive that Packed shows as a file or Unpacked shows as
// a directory. It lists itself.
type info struct {
	// name is the archive's file name.
	name string
	// size is the packed archive's length, or zero for a directory.
	size int64
	// mode is the type and permissions the archive shows.
	mode fs.FileMode
}

// Name returns the archive's file name.
func (i info) Name() string { return i.name }

// Size returns the packed archive's length.
func (i info) Size() int64 { return i.size }

// Mode returns the type and permissions the archive shows.
func (i info) Mode() fs.FileMode { return i.mode }

// Type returns the type the archive shows.
func (i info) Type() fs.FileMode { return i.mode.Type() }

// IsDir reports whether the archive shows as a directory.
func (i info) IsDir() bool { return i.mode.IsDir() }

// ModTime returns the zero time, so equal trees import equally.
func (i info) ModTime() time.Time { return time.Time{} }

// Sys returns nil.
func (i info) Sys() any { return nil }

// Info returns i itself.
func (i info) Info() (fs.FileInfo, error) { return i, nil }

// _ is a type assertion
var (
	_ fs.FileInfo = info{}
	_ fs.DirEntry = info{}
)
