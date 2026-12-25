package peernet

import (
	"sync"
	"testing/fstest"

	"github.com/paralin/modlock/session"
)

// contentShare holds the hosted mods' content in memory while guests read it,
// one copy for all who read the same build.
type contentShare struct {
	// mods are the directories of the built mods.
	mods []string

	// mu guards the fields below, and lets one call at a time read the disk.
	mu sync.Mutex
	// current is the copy of the newest build a guest reads, or nil while no
	// guest reads it.
	current *contentCopy
}

// contentCopy is the content of one build of the mods.
type contentCopy struct {
	// files holds the content, which no one changes.
	files fstest.MapFS
	// stamp is the session.ContentStamp of files.
	stamp string
	// readers counts the calls that read files, guarded by the share.
	readers int
}

// take returns the content of the mods' newest builds and the call that gives
// it back. The caller only reads the files. A build replaced while guests read
// the earlier one gets a copy of its own, and those guests finish theirs.
func (c *contentShare) take() (fstest.MapFS, func(), error) {
	// Read the content unless a guest already reads this build's.
	c.mu.Lock()
	defer c.mu.Unlock()
	stamp, err := session.ContentStamp(c.mods)
	if err != nil {
		return nil, nil, err
	}
	taken := c.current
	if taken == nil || taken.stamp != stamp {
		files, err := session.ReadContent(c.mods)
		if err != nil {
			return nil, nil, err
		}
		taken = &contentCopy{files: files, stamp: stamp}
		c.current = taken
	}
	taken.readers++

	// Drop the copy with its last reader.
	return taken.files, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if taken.readers--; taken.readers == 0 && c.current == taken {
			c.current = nil
		}
	}, nil
}
