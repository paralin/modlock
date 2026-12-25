package peernet

import (
	"context"
	"errors"
	"net"

	"github.com/aperturerobotics/controllerbus/bus"
	"github.com/aperturerobotics/controllerbus/directive"
	"github.com/aperturerobotics/starpc/srpc"
	"github.com/paralin/modlock/controllers"
	"github.com/paralin/modlock/gamelink"
	"github.com/s4wave/spacewave/net/link"
	"github.com/s4wave/spacewave/net/peer"
	"github.com/s4wave/spacewave/net/protocol"
)

// GameProtocolID identifies game streams between modlock peers, which
// gamelink forwards. The handshake's generation is the hosted session, so
// only a guest holding the join code reaches the server.
const GameProtocolID = protocol.ID("modlock/game/1")

// SessionProtocolID identifies the Session service a host serves its guests'
// daemons, one call per stream.
const SessionProtocolID = protocol.ID("modlock/session/1")

// hosting answers game streams to the local peer that name its session,
// forwarding each guest to the game server, while its controller runs.
type hosting struct {
	served

	// ctx ends the hosted session and every guest's forwarding.
	ctx context.Context
	// bus holds each guest's link while the host serves it.
	bus bus.Bus
	// local is the hosting peer.
	local peer.ID
	// session is the join code's secret.
	session uint64
	// target is the game server.
	target *net.UDPAddr
	// events receives each guest that joins or leaves.
	events func(*HostEvent)
	// sessions serves the Session service to guests.
	sessions *srpc.Server
	// controllers binds each guest's controllers to their slot.
	controllers *controllers.Hub
	// streams limits the streams each guest holds.
	streams guestStreams
}

// newHosting returns the session that forwards guests to the server on port
// and serves them what they see from guests.
func (s *Service) newHosting(ctx context.Context, port int, guests *sessionServer, events func(*HostEvent)) (*hosting, error) {
	// Serve the session and controller calls on one mux.
	mux := srpc.NewMux()
	if err := SRPCRegisterSession(mux, guests); err != nil {
		return nil, err
	}
	if err := controllers.SRPCRegisterControllerFeed(mux, &feedServer{hub: guests.controllers}); err != nil {
		return nil, err
	}

	// Forward games to the server on loopback.
	return &hosting{
		served:      served{name: "hosting", description: "hosted game session"},
		ctx:         ctx,
		bus:         s.node.GetBus(),
		local:       s.local,
		session:     guests.session,
		target:      &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port},
		events:      events,
		sessions:    srpc.NewServer(mux),
		controllers: guests.controllers,
	}, nil
}

// HandleDirective accepts game and session streams to the local peer.
func (h *hosting) HandleDirective(_ context.Context, inst directive.Instance) ([]directive.Resolver, error) {
	// Answer only streams opened to the hosting peer.
	d, ok := inst.GetDirective().(link.HandleMountedStream)
	if !ok || d.HandleMountedStreamLocalPeerID() != h.local {
		return nil, nil
	}

	// Take the game, its session calls and its controller feeds.
	switch d.HandleMountedStreamProtocolID() {
	case GameProtocolID, SessionProtocolID, controllers.FeedProtocolID:
		return directive.Resolvers(directive.NewValueResolver([]link.MountedStreamHandler{h})), nil
	}
	return nil, nil
}

// HandleMountedStream serves a session stream's call, and forwards a guest
// whose game stream names the session to the server until the guest or the
// session ends, closing any other stream. Each stream holds the guest's link
// while it is served.
func (h *hosting) HandleMountedStream(_ context.Context, mounted link.MountedStream) error {
	// Count the stream against its guest's limit.
	guest := mounted.GetPeerID()
	done, ok := h.streams.take(guest.String())
	if !ok {
		mounted.GetStream().Close()
		return errors.New("the guest holds too many streams")
	}

	// Serve a session call, which checks the join code, or a controller feed,
	// which feeds only the slot of the guest's own game stream.
	if id := mounted.GetProtocolID(); id == SessionProtocolID || id == controllers.FeedProtocolID {
		go func() {
			defer done()
			defer h.holdLink(guest)()
			strm := &progressStream{Stream: mounted.GetStream(), quiet: contentQuiet}
			defer strm.Close()
			h.sessions.HandleStream(withPeer(h.ctx, guest), strm)
		}()
		return nil
	}

	// Take the guest's game stream.
	messages, err := messagesOf(mounted)
	if err != nil {
		done()
		return err
	}
	go func() {
		// Hold the peer's link while this game stream runs.
		defer done()
		defer h.holdLink(guest)()

		// Refuse a guest without the join code.
		control := messages.Control()
		generation, err := gamelink.ReadGeneration(h.ctx, control)
		if err != nil || generation != h.session {
			messages.Close()
			return
		}

		// Forward the guest, reporting when it joins and leaves, and binding
		// its controllers to the slot its socket connects.
		h.events(&HostEvent{Body: &HostEvent_Joined{Joined: guest.String()}})
		release := func() {}
		_ = gamelink.Forward(h.ctx, h.target, messages, func(local *net.UDPAddr) error {
			release = h.controllers.Forward(guest.String(), local)
			return gamelink.AcceptGeneration(h.ctx, control)
		})
		release()
		h.events(&HostEvent{Body: &HostEvent_Left{Left: guest.String()}})
	}()
	return nil
}

// holdLink keeps the link to guest open until the returned release is called.
// A link the guest dialed stays open only while a directive references it on
// this side too; without one the transport closes it seconds after it opens,
// in the middle of the guest's game.
func (h *hosting) holdLink(guest peer.ID) func() {
	_, ref, err := h.bus.AddDirective(h.ctx, link.NewEstablishLinkWithPeer(h.local, guest), nil)
	if err != nil {
		return func() {}
	}
	return ref.Release
}
