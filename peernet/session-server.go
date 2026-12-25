package peernet

import (
	"context"
	"math"
	"time"

	"github.com/paralin/modlock/controllers"
	"github.com/paralin/modlock/session"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm/ui"
	"github.com/pkg/errors"
)

// errOtherSession refuses a guest whose join code names another session.
var errOtherSession = errors.New("the join code names another session")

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
		return errOtherSession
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

// Content streams the hosted mods' content addons. Each call checks the build
// directories, so a guest gets the newest build, and guests who read one build
// at once share one copy in memory.
func (s *sessionServer) Content(req *ContentRequest, strm SRPCSession_ContentStream) error {
	// Refuse a guest without the join code.
	if req.GetSession() != s.session {
		return errOtherSession
	}
	files, release, err := s.content.take()
	if err != nil {
		return err
	}
	defer release()
	return sendContent(files, strm.Send)
}

// follow applies the server's events from strm to the session until the caller
// stops or ctx ends, and passes lobby each rebuild and adoption result.
func (s *sessionServer) follow(ctx context.Context, strm SRPCPeerNet_HostStream, lobby *hostedLobby) {
	for {
		// Read the server's next event.
		in, err := strm.Recv()
		if err != nil {
			return
		}
		body, ok := in.GetBody().(*HostInput_Server)
		if !ok {
			continue
		}

		// Tell the lobby of an adopted configuration or a rebuilt mod, and the
		// guests of a line said.
		switch event := body.Server.GetBody().(type) {
		case *control.HostEvent_ServiceApplied:
			select {
			case lobby.results <- event.ServiceApplied:
			case <-ctx.Done():
				return
			}
		case *control.HostEvent_Started:
			if event.Started.GetReloaded() {
				select {
				case lobby.rebuilt <- struct{}{}:
				default:
				}
			}
		case *control.HostEvent_Chat:
			s.chat.Add(event.Chat)
		}

		// Follow each player's screen and slot.
		s.screens.Handle(body.Server)
		s.controllers.Follow(body.Server)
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
	//gostyle:timer deadline
	case <-time.After(session.FrameGap):
		return true
	case <-ctx.Done():
		return false
	}
}
