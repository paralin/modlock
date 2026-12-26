package peernet

import (
	"context"
	"io"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pkg/errors"
)

// partsHost is a host whose content is the parts next returns.
type partsHost struct {
	SRPCSessionClient
	// next returns the next part, or how the stream ends.
	next func(ctx context.Context) (*ContentPart, error)
	// refused is why the host serves no content, or nil.
	refused error
}

// Content starts the stream.
func (h *partsHost) Content(ctx context.Context, _ *ContentRequest) (SRPCSession_ContentClient, error) {
	if h.refused != nil {
		return nil, h.refused
	}
	return &partsStream{ctx: ctx, next: h.next}, nil
}

// partsStream is a content stream from a partsHost.
type partsStream struct {
	SRPCSession_ContentClient
	// ctx is the call's context.
	ctx context.Context
	// next returns the next part.
	next func(ctx context.Context) (*ContentPart, error)
}

// Recv returns the next part.
func (s *partsStream) Recv() (*ContentPart, error) { return s.next(s.ctx) }

// Close does nothing.
func (s *partsStream) Close() error { return nil }

// TestFetchContentLimitsFiles stops at a host that never stops naming files.
func TestFetchContentLimitsFiles(t *testing.T) {
	sent := 0
	host := &partsHost{next: func(context.Context) (*ContentPart, error) {
		sent++
		return &ContentPart{Path: "models/arena-0123abcd/" + strconv.Itoa(sent) + ".vmdl_c"}, nil
	}}
	if files, err := FetchContent(t.Context(), host, 7, nil); files != nil || !errors.Is(err, errContentLimit) {
		t.Errorf("fetched %d files, %v", len(files), err)
	}
	if sent != maxContentFiles+1 {
		t.Errorf("read %d files, want to stop after %d", sent, maxContentFiles)
	}
}

// TestFetchContentQuiet waits for a host as long as parts keep arriving, and
// ends a minute after the last.
func TestFetchContentQuiet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Send three slow parts, then nothing.
		const gap = contentQuiet - time.Second
		sent := 0
		host := &partsHost{next: func(ctx context.Context) (*ContentPart, error) {
			if sent++; sent <= 3 {
				time.Sleep(gap)
				return &ContentPart{Path: "maps/hl_arena.vpk", Data: []byte("map")}, nil
			}
			<-ctx.Done()
			return nil, ctx.Err()
		}}
		start := time.Now()
		var received uint64
		files, err := FetchContent(t.Context(), host, 7, func(n uint64) { received = n })
		if files != nil || err == nil || !strings.Contains(err.Error(), "stopped sending") {
			t.Errorf("fetched %v, %v", files, err)
		}
		if took := time.Since(start); took != 3*gap+contentQuiet || received != 9 {
			t.Errorf("ended after %v with %d bytes, want %v and 9", took, received, 3*gap+contentQuiet)
		}
	})
}

// TestFetchContentCanceled reports the caller's own end, which is no fault of
// the host's.
func TestFetchContentCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	host := &partsHost{next: func(ctx context.Context) (*ContentPart, error) {
		cancel()
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	if files, err := FetchContent(ctx, host, 7, nil); files != nil || !errors.Is(err, context.Canceled) {
		t.Errorf("fetched %v, %v", files, err)
	}
}

// TestPassContent passes the mods' content on. A join goes on without content
// that does not arrive, but ends when the host sends a file outside an addon
// or the game's program takes no more.
func TestPassContent(t *testing.T) {
	// one returns a host with one file.
	one := func(path string, end error) *partsHost {
		sent := false
		return &partsHost{next: func(context.Context) (*ContentPart, error) {
			if sent {
				return nil, end
			}
			sent = true
			return &ContentPart{Path: path, Data: []byte("map")}, nil
		}}
	}
	gone := errors.New("gone")
	for name, test := range map[string]struct {
		host *partsHost
		send error
		sent int
		want error
	}{
		"whole":              {one("maps/hl_arena.vpk", io.EOF), nil, 1, nil},
		"host gone":          {one("maps/hl_arena.vpk", gone), nil, 0, gone},
		"host refuses":       {&partsHost{refused: gone}, nil, 0, gone},
		"file outside":       {one("maps/dl_midtown.vpk", io.EOF), nil, 0, errContentName},
		"program takes none": {one("maps/hl_arena.vpk", io.EOF), gone, 1, gone},
	} {
		sent := 0
		files, err := FetchContent(t.Context(), test.host, 7, nil)
		if err == nil {
			err = sendContent(files, func(part *ContentPart) error {
				if part.GetPath() != "maps/hl_arena.vpk" || string(part.GetData()) != "map" {
					t.Errorf("%s: sent %v", name, part)
				}
				sent++
				return test.send
			})
		}
		if !errors.Is(err, test.want) || sent != test.sent {
			t.Errorf("%s: sent %d parts, %v; want %d, %v", name, sent, err, test.sent, test.want)
		}
	}
}
