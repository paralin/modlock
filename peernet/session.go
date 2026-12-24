package peernet

import (
	"context"
	"math"
	"time"

	"github.com/paralin/modlock/controllers"
	"github.com/paralin/modlock/session"
	"github.com/paralin/modlock/src/wasm/ui"
	"github.com/pkg/errors"
	"github.com/s4wave/spacewave/net/peer"
)

// sessionServer serves a hosted session's Session service.
type sessionServer struct {
	// session is the join code's secret.
	session uint64
	// content shares the content of the built mods the server runs.
	content contentShare
	// screens holds every player's screen.
	screens *session.Screens
	// chat holds the newest lines said.
	chat *session.Chat
	// controllers binds each guest's controllers to their slot.
	controllers *controllers.Hub
}

// Watch streams what the guest sees: whether they are in the server and the
// whole screen first, then at most one frame of changes, presence and new
// chat lines each FrameGap. Comparing screens instead of queuing the mods'
// changes means a slow guest gets the newest screen, never a backlog.
//
// Access is gated solely by the session join-code secret (req.GetSession() ==
// s.session); peer IDs in standalone P2P sessions are not bound to Steam IDs,
// so per-player screens are not confidential between peers who share a join
// code.
func (s *sessionServer) Watch(req *WatchRequest, strm SRPCSession_WatchStream) error {
	// Refuse a guest without the join code.
	ctx := strm.Context()
	if req.GetSession() != s.session {
		return errors.New("the join code names another session")
	}

	// Send presence and the screen whole, then each change and each line
	// said from now on.
	sent, wasPresent := &ui.Screen{}, false
	_, said, _ := s.chat.Since(math.MaxUint64)
	for reset := true; ; reset = false {
		lines, next, spoken := s.chat.Since(said)
		for _, line := range lines {
			if err := strm.Send(&SessionEvent{Body: &SessionEvent_Chat{Chat: line}}); err != nil {
				return err
			}
		}
		said = next

		// Send presence when it changes, then the screen's changes, if any.
		screen, present, changed := s.screens.Player(req.GetSteamId())
		if reset || present != wasPresent {
			if err := strm.Send(&SessionEvent{Body: &SessionEvent_Present{Present: present}}); err != nil {
				return err
			}
			wasPresent = present
		}
		changes := session.Changes(sent, screen)
		if reset || len(changes) != 0 || screen.GetPaused() != sent.GetPaused() {
			frame := &ScreenFrame{Changes: changes, Reset_: reset, Paused: screen.GetPaused()}
			if err := strm.Send(&SessionEvent{Body: &SessionEvent_Screen{Screen: frame}}); err != nil {
				return err
			}
			sent = screen
		}
		if !waitFrame(ctx, changed, spoken) {
			return nil
		}
	}
}

// waitFrame waits for changed or spoken, then for the gap between frames, and
// reports whether ctx is still open.
func waitFrame(ctx context.Context, changed, spoken <-chan struct{}) bool {
	select {
	case <-changed:
	case <-spoken:
	case <-ctx.Done():
		return false
	}
	select {
	case <-time.After(session.FrameGap):
		return true
	case <-ctx.Done():
		return false
	}
}

// feedServer serves the hosted session's ControllerFeed, binding each stream
// to the guest whose peer link it came over.
type feedServer struct {
	// hub binds the streams.
	hub *controllers.Hub
}

// Feed takes the guest's controllers for the slot its own game connection
// holds, until the guest or the session ends.
func (s *feedServer) Feed(strm controllers.SRPCControllerFeed_FeedStream) error {
	guest := peerOf(strm.Context())
	if guest == "" {
		return errors.New("controllers come only over a guest's peer link")
	}
	return s.hub.ServeFeed(guest.String(), strm)
}

// peerKey is the context key of the peer a session call came from.
type peerKey struct{}

// withPeer returns ctx carrying the peer a session call comes from.
func withPeer(ctx context.Context, id peer.ID) context.Context {
	return context.WithValue(ctx, peerKey{}, id)
}

// peerOf returns the peer a session call came from, or empty.
func peerOf(ctx context.Context) peer.ID {
	id, _ := ctx.Value(peerKey{}).(peer.ID)
	return id
}
