package peernet

import (
	"context"
	"crypto/rand"
	"encoding/binary"

	"github.com/paralin/modlock/controllers"
	"github.com/paralin/modlock/session"
	"github.com/paralin/modlock/src/host_app/control"
	pb "github.com/paralin/modlock/src/wasm/controllers"
	"github.com/pkg/errors"
)

// Host serves the local game server to guests holding the join code it sends
// first, until the call ends. The caller names the server, then sends its
// players and interfaces, which the host streams to each guest as their own
// screen. When the caller asks for a dev lobby, the host holds it open at the
// signaling service and reports where it stands; the call ending closes it.
func (s *Service) Host(strm SRPCPeerNet_HostStream) error {
	// Read the server's port.
	ctx, cancel := context.WithCancel(strm.Context())
	defer cancel()
	start, err := strm.Recv()
	if err != nil {
		return err
	}
	port := start.GetStart().GetPort()
	if port == 0 || port > 65535 {
		return errors.New("name the game server's port")
	}

	// Hold the daemon's one session once its peer is up and signed in,
	// since guests reach it only through signaling.
	if err := await(ctx, s.ready); err != nil {
		return err
	}
	if err := s.admission.Use(); err != nil {
		return err
	}
	if !s.hosting.CompareAndSwap(false, true) {
		return errors.New("this PC already hosts a session")
	}
	defer s.hosting.Store(false)

	// Follow the server's players, interfaces and chat until the caller
	// stops.
	events, queue := queueEvents(ctx)
	hub := controllers.NewHub(func(frames *pb.ControllerFrames) {
		queue(&HostEvent{Body: &HostEvent_Controllers{Controllers: frames}})
	})
	guests := &sessionServer{content: contentShare{mods: start.GetStart().GetMods()}, screens: session.NewScreens(0), chat: session.NewChat(), controllers: hub}
	lobby := &hostedLobby{
		req:     start.GetStart().GetLobby(),
		mods:    guests.content.mods,
		rebuilt: make(chan struct{}, 1),
		results: make(chan *control.ServiceResult, 16),
		events:  queue,
	}
	go func() {
		defer cancel()
		guests.follow(ctx, strm, lobby)
	}()

	// Pick the session's secret.
	var secret [8]byte
	for binary.BigEndian.Uint64(secret[:]) == 0 {
		_, _ = rand.Read(secret[:])
	}
	code := JoinCode{Host: s.local, Session: binary.BigEndian.Uint64(secret[:])}
	guests.session, lobby.secret = code.Session, code.Session

	// Answer guests, sending each change in order, and feed the host's own
	// player from this PC's controllers.
	queue(&HostEvent{Body: &HostEvent_JoinCode{JoinCode: code.String()}})
	h, err := s.newHosting(ctx, int(port), guests, queue)
	if err != nil {
		return err
	}
	release, err := s.node.GetBus().AddController(ctx, h, nil)
	if err != nil {
		return err
	}
	defer release()
	go controllers.FeedLocal(ctx, hub, nil)
	go s.reportPaused(ctx, queue)

	// Hold the dev lobby beside the session, when asked for.
	if lobby.req != nil {
		held := make(chan struct{})
		defer func() {
			cancel()
			<-held
		}()
		go func() {
			defer close(held)
			s.holdLobby(ctx, lobby)
		}()
	}

	// Send events until the call ends.
	return sendEvents(ctx, events, strm.Send)
}

// eventQueue is how many host events wait before senders block.
const eventQueue = 16

// queueEvents returns a channel of host events and a sender that stops
// waiting once ctx ends.
func queueEvents(ctx context.Context) (<-chan *HostEvent, func(*HostEvent)) {
	events := make(chan *HostEvent, eventQueue)
	return events, func(event *HostEvent) {
		select {
		case events <- event:
		case <-ctx.Done():
		}
	}
}

// sendEvents forwards queued events to send until ctx ends or send fails.
func sendEvents(ctx context.Context, events <-chan *HostEvent, send func(*HostEvent) error) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case event := <-events:
			if err := send(event); err != nil {
				return err
			}
		}
	}
}

// reportPaused sends a paused event each time the admission stops or resumes
// letting new guests reach the session, until ctx ends. Hosting continues
// meanwhile: the admission opens again on its own once the creator signs in.
func (s *Service) reportPaused(ctx context.Context, send func(*HostEvent)) {
	paused := ""
	for {
		changed := s.admission.Changed()
		next := ""
		if err := s.admission.Paused(); err != nil {
			next = err.Error()
		}
		if next != paused {
			paused = next
			send(&HostEvent{Body: &HostEvent_Paused{Paused: next}})
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return
		}
	}
}
