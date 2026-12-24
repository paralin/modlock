package space

import (
	"context"
	"time"

	"github.com/pkg/errors"
	"github.com/s4wave/spacewave/db/unixfs"
	unixfs_world "github.com/s4wave/spacewave/db/unixfs/world"
	"github.com/s4wave/spacewave/db/world"
)

// FS is an open UnixFS object in the Space.
type FS struct {
	// Handle is the object's root directory.
	Handle *unixfs.FSHandle
	// Cursor is the watching cursor Handle reads through, open until Release.
	Cursor *unixfs_world.FSCursor
	// Key is the object's key in the World.
	Key string
	// Type is the object's UnixFS kind.
	Type unixfs_world.FSType
	// World is the World the object lives in.
	World world.WorldState
	// release closes the handle and its cursor.
	release func()
}

// Release closes the object.
func (f *FS) Release() {
	f.release()
}

// OpenFS opens the UnixFS object at key, creating an empty one when absent.
func (s *Space) OpenFS(ctx context.Context, key string) (*FS, error) {
	// Create the object the first time.
	_, found, err := s.ws.GetObject(ctx, key)
	if err != nil {
		return nil, err
	}
	if !found {
		if _, _, err := unixfs_world.FsInit(ctx, s.ws, s.sender, key, fsType, nil, false, time.Now()); err != nil {
			return nil, errors.Wrapf(err, "create %s", key)
		}
	}

	// Open its root, following its later changes.
	cursor, err := unixfs_world.FollowUnixfsRef(ctx, s.le, s.ws, &unixfs_world.UnixfsRef{ObjectKey: key}, s.sender, true)
	if err != nil {
		return nil, errors.Wrapf(err, "open %s", key)
	}
	handle, err := unixfs.NewFSHandle(cursor)
	if err != nil {
		cursor.Release()
		return nil, err
	}
	return &FS{Handle: handle, Cursor: cursor, Key: key, Type: fsType, World: s.ws, release: func() {
		handle.Release()
		cursor.Release()
	}}, nil
}
