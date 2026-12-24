package peernet

import (
	"context"
	"io"
	"maps"
	"slices"
	"sync"
	"testing/fstest"
	"time"

	"github.com/paralin/modlock/check"
	"github.com/paralin/modlock/session"
	"github.com/pkg/errors"
)

// contentPart is the most of a file one ContentPart carries, well under the
// largest message a stream takes.
const contentPart = 1 << 20

// Content streams the hosted mods' content addons. Each call checks the build
// directories, so a guest gets the newest build, and guests who read one build
// at once share one copy in memory.
func (s *sessionServer) Content(req *ContentRequest, strm SRPCSession_ContentStream) error {
	// Refuse a guest without the join code.
	if req.GetSession() != s.session {
		return errors.New("the join code names another session")
	}
	files, release, err := s.content.take()
	if err != nil {
		return err
	}
	defer release()
	return sendContent(files, strm.Send)
}

// sendContent sends each file of files in parts of at most contentPart bytes,
// in path order. An empty file is one empty part.
func sendContent(files fstest.MapFS, send func(*ContentPart) error) error {
	for _, path := range slices.Sorted(maps.Keys(files)) {
		data := files[path].Data
		for first := true; first || len(data) != 0; first = false {
			n := min(len(data), contentPart)
			if err := send(&ContentPart{Path: path, Data: data[:n]}); err != nil {
				return err
			}
			data = data[n:]
		}
	}
	return nil
}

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

// contentQuiet bounds the wait for each part of a session's content, so a
// host that stops answering fails the fetch this long after its last part,
// while a large map that keeps arriving takes as long as it needs.
const contentQuiet = time.Minute

// maxContentBytes, maxContentFileBytes, and maxContentFiles cap the RAM an
// untrusted host's Content stream can allocate in FetchContent.
const (
	maxContentBytes     uint64 = 1 << 30
	maxContentFileBytes uint64 = 512 << 20
	maxContentFiles            = 4096
)

var (
	// errContentName reports content from a host with a file name
	// check.ContentName refuses.
	errContentName = errors.New("the host's content has a file outside an addon")
	// errContentLimit reports content from a host that exceeds FetchContent's
	// byte or file count caps.
	errContentLimit = errors.New("the host's content exceeds the size limit")
)

// FetchContent returns the content addons of the session the host serves, as
// session.ReadContent read them on the host: each mod's compiled Panorama
// content and assets, and the archive of each map a mod ships, as
// maps/<map>.vpk. It returns every file or an error, never part of one, since
// a partial file breaks the package, and refuses the whole content at the
// first name check.ContentName refuses, since the host is anyone who handed
// out a join code. progress, when set, receives the bytes received so far
// after each part.
func FetchContent(ctx context.Context, host SRPCSessionClient, session uint64, progress func(uint64)) (fstest.MapFS, error) {
	// Fail the fetch when the host stays quiet past contentQuiet.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	quiet := time.AfterFunc(contentQuiet, cancel)
	defer quiet.Stop()
	parts, err := host.Content(ctx, &ContentRequest{Session: session})
	if err != nil {
		return nil, err
	}
	defer parts.Close()

	// Join each file's parts, which arrive in order.
	files := fstest.MapFS{}
	var received uint64
	for {
		part, err := parts.Recv()
		switch {
		case errors.Is(err, io.EOF):
			return files, nil
		case err != nil && ctx.Err() != nil && !quiet.Stop():
			return nil, errors.New("the host stopped sending its content")
		case err != nil:
			return nil, err
		}
		quiet.Reset(contentQuiet)
		file := files[part.GetPath()]
		if file == nil {
			if len(files) >= maxContentFiles {
				return nil, errContentLimit
			}
			if _, err := check.ContentName(part.GetPath()); err != nil {
				return nil, errors.Wrap(errContentName, err.Error())
			}
			file = &fstest.MapFile{Mode: 0o644}
			files[part.GetPath()] = file
		}
		chunk := uint64(len(part.GetData()))
		if uint64(len(file.Data))+chunk > maxContentFileBytes || received+chunk > maxContentBytes {
			return nil, errContentLimit
		}
		file.Data = append(file.Data, part.GetData()...)
		received += chunk
		if progress != nil {
			progress(received)
		}
	}
}
