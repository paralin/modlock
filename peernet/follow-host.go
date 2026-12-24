package peernet

import (
	"context"
	"sync"
	"time"

	"github.com/aperturerobotics/starpc/srpc"
	"github.com/paralin/modlock/controllers"
	"github.com/paralin/modlock/gamelink"
	"github.com/pkg/errors"
	"github.com/s4wave/spacewave/net/peer"
	"github.com/s4wave/spacewave/net/protocol"
	stream_srpc "github.com/s4wave/spacewave/net/stream/srpc"
)

// Join links to the session the code names and serves it to the local game
// on a loopback port until the game leaves or the call ends.
func (s *Service) Join(req *JoinRequest, strm SRPCPeerNet_JoinStream) error {
	// Read the code and wait for the local peer, which links only while
	// signed in.
	ctx := strm.Context()
	code, err := ParseJoinCode(req.GetCode())
	if err != nil {
		return err
	}
	if err := await(ctx, s.ready); err != nil {
		return err
	}
	if err := s.admission.Use(); err != nil {
		return err
	}

	// Send each event whole, since the join and its content both send.
	var sending sync.Mutex
	send := func(event *JoinEvent) error {
		sending.Lock()
		defer sending.Unlock()
		return strm.Send(event)
	}

	// Link to the host and wait for it to accept the session, reporting each
	// step meanwhile and ending at the deadline with its cause.
	found := newPresence()
	follow, stopFollow := context.WithCancel(ctx)
	go found.follow(follow, s.node.GetBus(), s.local, code.Host)
	client, err := awaitLink(ctx, s.admission, found, joinDeadline, req.GetLobby(), func(ctx context.Context) (*gamelink.Client, error) {
		return gamelink.Dial(ctx, s.node.GetBus(), GameProtocolID, s.local, code.Host, code.Session)
	}, send)
	stopFollow()
	if err != nil {
		return err
	}
	defer client.Close()

	// Send the mods' content, then the address, so the game mounts the
	// content before it starts. Without the content the game still plays a
	// stock map, drawing the mods' resources as errors, but a host that sends
	// a file outside an addon ends the join.
	host := NewSRPCSessionClient(s.dialHost(code.Host, SessionProtocolID))
	files, err := FetchContent(ctx, host, code.Session, nil)
	switch {
	case errors.Is(err, errContentName):
		return err
	case err == nil:
		err = sendContent(files, func(part *ContentPart) error {
			return send(&JoinEvent{Body: &JoinEvent_Content{Content: part}})
		})
		if err != nil {
			return err
		}
	}
	if err := send(&JoinEvent{Body: &JoinEvent_Address{Address: client.Address()}}); err != nil {
		return err
	}

	// Stream what the player sees while the game plays.
	if req.GetSteamId() != 0 {
		watch, cancel := context.WithCancel(ctx)
		defer cancel()
		go s.watch(watch, host, &WatchRequest{Session: code.Session, SteamId: req.GetSteamId()}, send)
	}

	// Feed the player's controllers while the host's mods watch them.
	feed, stopFeed := context.WithCancel(ctx)
	defer stopFeed()
	go controllers.FeedHost(feed, controllers.NewSRPCControllerFeedClient(s.dialHost(code.Host, controllers.FeedProtocolID)), nil)

	// Report the game's arrival, then hold until it leaves.
	select {
	case <-client.Arrived():
		if err := send(&JoinEvent{Body: &JoinEvent_Arrived{Arrived: true}}); err != nil {
			return err
		}
	case <-client.Done():
	}
	if err := client.Wait(); err != nil && !errors.Is(err, gamelink.ErrGameLeft) && ctx.Err() == nil {
		return err
	}
	return nil
}

// dialHost returns a client that opens a stream of protocol id to host for each
// call.
func (s *Service) dialHost(host peer.ID, id protocol.ID) srpc.Client {
	return srpc.NewClient(stream_srpc.NewOpenStreamFunc(s.node.GetBus(), id, s.local, host, 0))
}

// watch forwards what the player sees from the host until ctx ends, watching
// again after a lost stream. Each watch starts with the whole screen, so the
// guest never applies a change to a screen it lacks. A lost stream clears the
// screen: the host that holds it may be gone with its server, and a screen
// left standing would keep the game's HUD hidden in the player's next game.
func (s *Service) watch(ctx context.Context, host SRPCSessionClient, req *WatchRequest, send func(*JoinEvent) error) {
	for {
		// Forward each frame and line until the stream ends.
		events, err := host.Watch(ctx, req)
		for err == nil {
			var event *SessionEvent
			if event, err = events.Recv(); err == nil {
				if forward := joinEvent(event); forward != nil {
					err = send(forward)
				}
			}
		}

		// Clear the screen until the next watch sends it whole.
		if ctx.Err() == nil {
			_ = send(&JoinEvent{Body: &JoinEvent_Screen{Screen: &ScreenFrame{Reset_: true}}})
		}

		// Watch again after a pause, unless the call ended.
		select {
		case <-ctx.Done():
			return
		//gostyle:timer backoff
		case <-time.After(time.Second):
		}
	}
}

// joinEvent returns the Join event that reports a session event, or nil for
// one a Join does not carry: the guest's presence, which Join reports as the
// game's arrival.
func joinEvent(event *SessionEvent) *JoinEvent {
	switch body := event.GetBody().(type) {
	case *SessionEvent_Chat:
		return &JoinEvent{Body: &JoinEvent_Chat{Chat: body.Chat}}
	case *SessionEvent_Screen:
		return &JoinEvent{Body: &JoinEvent_Screen{Screen: body.Screen}}
	default:
		return nil
	}
}
