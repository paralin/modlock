package controllers

import (
	"context"

	pb "github.com/paralin/modlock/src/wasm/controllers"
)

// Feed is one controller stream: a guest's, or the host player's own when
// its guest is empty.
type Feed struct {
	// hub binds the feed.
	hub *Hub
	// guest identifies the guest's peer, or is empty for the host's own player.
	guest string
	// changed holds a token when the feed's want may have changed.
	changed chan struct{}
	// bound is the slot the feed's frames go to, or -1, guarded by the hub.
	bound int32
}

// Close ends the feed's stream, ending its player's stream at the server.
func (f *Feed) Close() {
	// Drop the feed, then end its slot's stream.
	h := f.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.feeds, f)
	h.bind(f, -1)
}

// Want returns the feed's want: its slot, or -1, with the epoch the mods
// watch it at, zero when they do not, and their command binding.
func (f *Feed) Want() *pb.ControllerWant {
	// Read the slot and its want together.
	h := f.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	if f.bound < 0 {
		return &pb.ControllerWant{Player: -1}
	}
	want := h.wants[f.bound]
	return &pb.ControllerWant{Player: f.bound, Epoch: want.GetEpoch(), Binding: want.GetBinding()}
}

// Frame passes a frame from the feed to its slot's player while the mods
// watch them, and drops it otherwise.
func (f *Feed) Frame(frame *pb.ControllerFrame) {
	// Drop a frame for no slot or an unwatched one.
	h := f.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	if f.bound < 0 || h.wants[f.bound].GetEpoch() == 0 {
		return
	}

	// Pass it to the slot's player.
	h.send(&pb.ControllerFrames{Player: f.bound, Frames: []*pb.ControllerFrame{frame}})
}

// Serve sends the feed's want to want each time it changes, starting with
// the current one, until ctx ends or want fails.
func (f *Feed) Serve(ctx context.Context, want func(*pb.ControllerWant) error) error {
	sent := &pb.ControllerWant{Player: -2}
	for {
		if next := f.Want(); !next.EqualVT(sent) {
			sent = next
			if err := want(sent); err != nil {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-f.changed:
		}
	}
}
