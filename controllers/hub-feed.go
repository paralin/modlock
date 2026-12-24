package controllers

import (
	"context"
	"time"

	pb "github.com/paralin/modlock/src/wasm/controllers"
	"github.com/pkg/errors"
	"golang.org/x/time/rate"
)

// maxFrameSize is the most bytes one encoded frame takes. A full frame spends
// about 300 on a device, so it holds every device a PC has.
const maxFrameSize = 16 << 10

// frameInterval is the shortest gap between frames a feed may keep up, half
// the reader's own.
const frameInterval = MinInterval / 2

// frameBurst is how many frames a feed may send at once, the most a client
// sends in 8 seconds, for the frames a stalled link delivers together.
const frameBurst = int(8 * time.Second / MinInterval)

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
	// pace limits the feed's frames to what a client's reader can send.
	pace *rate.Limiter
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
// watch them, and drops it otherwise. It passes on no frame larger or sent
// faster than a client's reader sends them, and returns an error for one, on
// which the caller ends the feed. The hub's other feeds go on.
func (f *Feed) Frame(frame *pb.ControllerFrame) error {
	// Refuse a frame no reader sends, since every feed shares the hub's sender.
	if size := frame.SizeVT(); size > maxFrameSize {
		return errors.Errorf("a controller frame of %d bytes is over the limit of %d", size, maxFrameSize)
	}
	if !f.pace.Allow() {
		return errors.New("the controller frames come faster than a reader sends them")
	}

	// Drop a frame for no slot or an unwatched one.
	h := f.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	if f.bound < 0 || h.wants[f.bound].GetEpoch() == 0 {
		return nil
	}

	// Pass it to the slot's player.
	h.send(&pb.ControllerFrames{Player: f.bound, Frames: []*pb.ControllerFrame{frame}})
	return nil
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
