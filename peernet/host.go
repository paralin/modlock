package peernet

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aperturerobotics/controllerbus/bus"
	"github.com/aperturerobotics/controllerbus/controller"
	"github.com/aperturerobotics/controllerbus/directive"
	"github.com/aperturerobotics/starpc/srpc"
	"github.com/paralin/modlock/controllers"
	"github.com/paralin/modlock/gamelink"
	"github.com/paralin/modlock/peernet/internal/guest"
	"github.com/paralin/modlock/session"
	"github.com/paralin/modlock/src/host_app/control"
	pb "github.com/paralin/modlock/src/wasm/controllers"
	"github.com/pkg/errors"
	"github.com/s4wave/spacewave/net/link"
	"github.com/s4wave/spacewave/net/peer"
	"github.com/s4wave/spacewave/net/protocol"
	"github.com/s4wave/spacewave/net/stream"
	stream_srpc "github.com/s4wave/spacewave/net/stream/srpc"
)

// GameProtocolID identifies game streams between modlock peers, which
// gamelink forwards. The handshake's generation is the hosted session, so
// only a guest holding the join code reaches the server.
const GameProtocolID = protocol.ID("modlock/game/1")

// SessionProtocolID identifies the Session service a host serves its guests'
// daemons, one call per stream.
const SessionProtocolID = protocol.ID("modlock/session/1")

// JoinCode names a hosted session: the host's peer and the session's secret.
type JoinCode struct {
	// Host is the hosting PC's peer.
	Host peer.ID
	// Session is the session's nonzero secret.
	Session uint64
}

// String formats the code as the peer, a dash and the session in hex. Peer
// IDs are base58, which has no dash.
func (c JoinCode) String() string {
	return c.Host.String() + "-" + strconv.FormatUint(c.Session, 16)
}

// ParseJoinCode reads a code that JoinCode.String formatted.
func ParseJoinCode(code string) (JoinCode, error) {
	// Split the peer from the session.
	host, session, ok := strings.Cut(strings.TrimSpace(code), "-")
	if !ok {
		return JoinCode{}, errors.New("a join code is the host's peer, a dash and the session")
	}
	id, err := peer.IDB58Decode(host)
	if err != nil {
		return JoinCode{}, errors.Wrap(err, "read the join code's peer")
	}

	// Read the session, which is never zero.
	secret, err := strconv.ParseUint(session, 16, 64)
	if err != nil || secret == 0 {
		return JoinCode{}, errors.New("the join code's session is not valid")
	}
	return JoinCode{Host: id, Session: secret}, nil
}

// hosting answers game streams to the local peer that name its session,
// forwarding each guest to the game server, while its controller runs.
type hosting struct {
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
	streams guest.Streams
}

// GetControllerInfo identifies the hosted session.
func (h *hosting) GetControllerInfo() *controller.Info {
	return controller.NewInfo("modlock/peernet/hosting", controller.MustParseVersion("0.0.1"), "hosted game session")
}

// Execute does nothing; guests arrive as streams.
func (h *hosting) Execute(context.Context) error { return nil }

// Close does nothing; forwarding ends with ctx.
func (h *hosting) Close() error { return nil }

// HandleDirective accepts game and session streams to the local peer.
func (h *hosting) HandleDirective(_ context.Context, inst directive.Instance) ([]directive.Resolver, error) {
	d, ok := inst.GetDirective().(link.HandleMountedStream)
	if !ok || d.HandleMountedStreamLocalPeerID() != h.local {
		return nil, nil
	}
	switch d.HandleMountedStreamProtocolID() {
	case GameProtocolID, SessionProtocolID, controllers.FeedProtocolID:
		return directive.Resolvers(directive.NewValueResolver([]link.MountedStreamHandler{h})), nil
	default:
		return nil, nil
	}
}

// HandleMountedStream serves a session stream's call, and forwards a guest
// whose game stream names the session to the server until the guest or the
// session ends, closing any other stream and any past the guest's limit. Each
// stream holds the guest's link while it is served.
func (h *hosting) HandleMountedStream(_ context.Context, mounted link.MountedStream) error {
	// Count the stream against its guest's limit.
	done, ok := h.streams.Take(mounted.GetPeerID().String())
	if !ok {
		mounted.GetStream().Close()
		return errors.New("the guest holds too many streams")
	}

	// Serve a session call, which checks the join code, or a controller feed,
	// which feeds only the slot of the guest's own game stream.
	if id := mounted.GetProtocolID(); id == SessionProtocolID || id == controllers.FeedProtocolID {
		go func() {
			defer done()
			defer h.holdLink(mounted.GetPeerID())()
			strm := &guest.ProgressStream{Stream: mounted.GetStream(), Quiet: contentQuiet}
			defer strm.Close()
			h.sessions.HandleStream(withPeer(h.ctx, mounted.GetPeerID()), strm)
		}()
		return nil
	}

	// Take the guest's game stream.
	messages, ok := mounted.GetStream().(stream.MessageStream)
	if !ok {
		done()
		mounted.GetStream().Close()
		return errors.New("the game stream carries no messages")
	}
	id := mounted.GetPeerID().String()
	go func() {
		// Hold the peer's link while this game stream runs.
		defer done()
		defer h.holdLink(mounted.GetPeerID())()

		// Refuse a guest without the join code.
		control := messages.Control()
		generation, err := gamelink.ReadGeneration(h.ctx, control)
		if err != nil || generation != h.session {
			messages.Close()
			return
		}

		// Forward the guest, reporting when it joins and leaves, and binding
		// its controllers to the slot its socket connects.
		h.events(&HostEvent{Body: &HostEvent_Joined{Joined: id}})
		release := func() {}
		_ = gamelink.Forward(h.ctx, h.target, messages, func(local *net.UDPAddr) error {
			release = h.controllers.Forward(id, local)
			return gamelink.AcceptGeneration(h.ctx, control)
		})
		release()
		h.events(&HostEvent{Body: &HostEvent_Left{Left: id}})
	}()
	return nil
}

// holdLink keeps the link to a guest open until the returned release is called.
// A link the guest dialed stays open only while a directive references it on
// this side too; without one the transport closes it seconds after it opens,
// in the middle of the guest's game.
func (h *hosting) holdLink(id peer.ID) func() {
	_, ref, err := h.bus.AddDirective(h.ctx, link.NewEstablishLinkWithPeer(h.local, id), nil)
	if err != nil {
		return func() {}
	}
	return ref.Release
}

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
	screens, chat := session.NewScreens(0), session.NewChat()
	events := make(chan *HostEvent, 16)
	queue := func(event *HostEvent) {
		select {
		case events <- event:
		case <-ctx.Done():
		}
	}
	hub := controllers.NewHub(func(frames *pb.ControllerFrames) {
		queue(&HostEvent{Body: &HostEvent_Controllers{Controllers: frames}})
	})
	manifestChanged := make(chan struct{}, 1)
	results := make(chan *control.ServiceResult, 16)
	go func() {
		defer cancel()
		for {
			in, err := strm.Recv()
			if err != nil {
				return
			}
			event := in.GetServer()
			if result := event.GetServiceApplied(); result != nil {
				select {
				case results <- result:
				case <-ctx.Done():
					return
				}
			}
			if event.GetStarted().GetReloaded() {
				select {
				case manifestChanged <- struct{}{}:
				default:
				}
			}
			if line := event.GetChat(); line != nil {
				chat.Add(line)
			}
			if event != nil {
				screens.Handle(event)
				hub.Follow(event)
			}
		}
	}()

	// Pick the session's secret.
	var secret [8]byte
	for binary.BigEndian.Uint64(secret[:]) == 0 {
		_, _ = rand.Read(secret[:])
	}
	code := JoinCode{Host: s.local, Session: binary.BigEndian.Uint64(secret[:])}

	// Answer guests, sending each change in order, and feed the host's own
	// player from this PC's controllers.
	events <- &HostEvent{Body: &HostEvent_JoinCode{JoinCode: code.String()}}
	guests := &sessionServer{session: code.Session, content: contentShare{mods: start.GetStart().GetMods()}, screens: screens, chat: chat, controllers: hub}
	h, err := s.newHosting(ctx, int(port), guests, queue)
	if err != nil {
		return err
	}
	go controllers.FeedLocal(ctx, hub, nil)
	go s.reportPaused(ctx, queue)
	release, err := s.node.GetBus().AddController(ctx, h, nil)
	if err != nil {
		return err
	}
	defer release()

	// Hold the dev lobby beside the session, when asked for.
	if lobby := start.GetStart().GetLobby(); lobby != nil {
		lobbyDone := make(chan struct{})
		defer func() {
			cancel()
			<-lobbyDone
		}()
		go func() {
			defer close(lobbyDone)
			s.holdLobby(ctx, lobby, start.GetStart().GetMods(), manifestChanged, results, code.Session, func(state *LobbyState) {
				h.events(&HostEvent{Body: &HostEvent_Lobby{Lobby: state}})
			}, func(setup *control.ServiceReply) {
				h.events(&HostEvent{Body: &HostEvent_Setup{Setup: setup}})
			})
		}()
	}

	// Send events until the call ends.
	for {
		select {
		case <-ctx.Done():
			return nil
		case event := <-events:
			if err := strm.Send(event); err != nil {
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

// newHosting returns the session that forwards guests to the server on port
// and serves them what they see from guests.
func (s *Service) newHosting(ctx context.Context, port int, guests *sessionServer, events func(*HostEvent)) (*hosting, error) {
	mux := srpc.NewMux()
	if err := SRPCRegisterSession(mux, guests); err != nil {
		return nil, err
	}
	if err := controllers.SRPCRegisterControllerFeed(mux, &feedServer{hub: guests.controllers}); err != nil {
		return nil, err
	}
	return &hosting{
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
	host := NewSRPCSessionClient(srpc.NewClient(stream_srpc.NewOpenStreamFunc(s.node.GetBus(), SessionProtocolID, s.local, code.Host, 0)))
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
	go controllers.FeedHost(feed, controllers.NewSRPCControllerFeedClient(srpc.NewClient(stream_srpc.NewOpenStreamFunc(s.node.GetBus(), controllers.FeedProtocolID, s.local, code.Host, 0))), nil)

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
