// Package guest bounds what one guest of a hosted session can hold of the
// host: the streams it has open, and the time a write waits for it.
package guest

import "sync"

// MaxStreams is the most streams a host serves one guest at once. A guest
// holds up to four, for the game, the screen, the content and the controllers,
// and may open each again before the host sees that a lost one ended.
const MaxStreams = 16

// Streams counts the streams a host serves each guest. The zero value counts
// none.
type Streams struct {
	// mu guards open.
	mu sync.Mutex
	// open counts each guest's streams, by peer.
	open map[string]int
}

// Take counts one more stream for guest and returns the call that ends it, or
// false when the guest holds MaxStreams already.
func (g *Streams) Take(guest string) (func(), bool) {
	// Count the stream, within the limit.
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.open[guest] >= MaxStreams {
		return nil, false
	}
	if g.open == nil {
		g.open = make(map[string]int)
	}
	g.open[guest]++

	// Forget the guest with its last stream.
	return func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		if g.open[guest]--; g.open[guest] == 0 {
			delete(g.open, guest)
		}
	}, true
}
