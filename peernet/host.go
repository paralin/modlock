package peernet

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"math"
	"net"
	"path/filepath"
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

// newJoinCode names a new session of host with a secret of its own.
func newJoinCode(host peer.ID) JoinCode {
	var secret [8]byte
	for binary.BigEndian.Uint64(secret[:]) == 0 {
		_, _ = rand.Read(secret[:])
	}
	return JoinCode{Host: host, Session: binary.BigEndian.Uint64(secret[:])}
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
	// send receives each guest that joins or leaves.
	send func(*HostEvent)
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
	// which feeds only the slot of the guest's own game stream, and forward a
	// game stream.
	id := mounted.GetPeerID()
	serve := func() { h.serveCall(id, mounted.GetStream()) }
	if mounted.GetProtocolID() == GameProtocolID {
		messages, ok := mounted.GetStream().(stream.MessageStream)
		if !ok {
			done()
			mounted.GetStream().Close()
			return errors.New("the game stream carries no messages")
		}
		serve = func() { h.forwardGame(id.String(), messages) }
	}

	// Hold the peer's link while the stream is served.
	go func() {
		defer done()
		defer h.holdLink(id)()
		serve()
	}()
	return nil
}

// serveCall answers the call a guest makes on strm.
func (h *hosting) serveCall(id peer.ID, strm stream.Stream) {
	call := &guest.ProgressStream{Stream: strm, Quiet: contentQuiet}
	defer call.Close()
	h.sessions.HandleStream(withPeer(h.ctx, id), call)
}

// forwardGame forwards a guest's game stream to the server when it names the
// session, until the guest or the session ends.
func (h *hosting) forwardGame(id string, messages stream.MessageStream) {
	// Refuse a guest without the join code.
	control := messages.Control()
	generation, err := gamelink.ReadGeneration(h.ctx, control)
	if err != nil || generation != h.session {
		messages.Close()
		return
	}

	// Forward the guest, reporting when it joins and leaves, and binding its
	// controllers to the slot its socket connects.
	h.send(&HostEvent{Body: &HostEvent_Joined{Joined: id}})
	release := func() {}
	_ = gamelink.Forward(h.ctx, h.target, messages, func(local *net.UDPAddr) error {
		release = h.controllers.Forward(id, local)
		return gamelink.AcceptGeneration(h.ctx, control)
	})
	release()
	h.send(&HostEvent{Body: &HostEvent_Left{Left: id}})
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
	first, err := strm.Recv()
	if err != nil {
		return err
	}
	start := first.GetStart()
	port := start.GetPort()
	if port == 0 || port > math.MaxUint16 {
		return errors.New("name the game server's port")
	}

	// Hold the daemon's one session, which guests reach only through
	// signaling.
	if err := s.awaitLinkable(ctx); err != nil {
		return err
	}
	if !s.hosting.CompareAndSwap(false, true) {
		return errors.New("this PC already hosts a session")
	}
	defer s.hosting.Store(false)

	// Queue each change for the caller in order, the join code first.
	events, send := queueEvents(ctx)
	code := newJoinCode(s.local)
	send(&HostEvent{Body: &HostEvent_JoinCode{JoinCode: code.String()}})

	// Follow the server's players, interfaces and chat until the caller
	// stops.
	server := newHostedServer(code.Session, start.GetMods(), send)
	go func() {
		defer cancel()
		server.follow(ctx, strm)
	}()

	// Answer guests, and feed the host's own player from this PC's
	// controllers.
	release, err := s.serveGuests(ctx, int(port), server.guests, send)
	if err != nil {
		return err
	}
	defer release()
	go controllers.FeedLocal(ctx, server.guests.controllers, nil)
	go s.reportPaused(ctx, send)

	// Hold the dev lobby beside the session, when asked for, and close it
	// before the call returns.
	if req := start.GetLobby(); req != nil {
		defer newLobby(s, req, server, send).start(ctx, cancel)()
	}
	return sendEvents(ctx, events, strm.Send)
}

// eventQueue is how many events wait for the caller of Host, and how many
// results of its server wait for the lobby, before the next one blocks.
const eventQueue = 16

// queueEvents returns a queue of events and the call that adds one, which
// waits for room until ctx ends.
func queueEvents(ctx context.Context) (<-chan *HostEvent, func(*HostEvent)) {
	events := make(chan *HostEvent, eventQueue)
	return events, func(event *HostEvent) {
		select {
		case events <- event:
		case <-ctx.Done():
		}
	}
}

// sendEvents sends each event in order until ctx ends or a send fails.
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

// hostedServer keeps what the caller of Host reports of its game server.
type hostedServer struct {
	// guests serves the players' screens, the chat and the controllers.
	guests *sessionServer
	// manifest is the path of the hosted mod's manifest, or empty without one.
	manifest string
	// reloaded receives a value after the server reloads its mods. One value
	// covers every reload since the last was taken.
	reloaded chan struct{}
	// applied receives the result of each setup the server applied.
	applied chan *control.ServiceResult
}

// newHostedServer constructs a server running the built mods for the guests
// who name the session secret. send receives its players' controllers.
func newHostedServer(secret uint64, mods []string, send func(*HostEvent)) *hostedServer {
	h := &hostedServer{
		guests: &sessionServer{
			session: secret,
			content: contentShare{mods: mods},
			screens: session.NewScreens(0),
			chat:    session.NewChat(),
			controllers: controllers.NewHub(func(frames *pb.ControllerFrames) {
				send(&HostEvent{Body: &HostEvent_Controllers{Controllers: frames}})
			}),
		},
		reloaded: make(chan struct{}, 1),
		applied:  make(chan *control.ServiceResult, eventQueue),
	}
	if len(mods) != 0 {
		h.manifest = filepath.Join(mods[0], "mod.json")
	}
	return h
}

// follow records each event the caller sends until the stream or ctx ends.
func (h *hostedServer) follow(ctx context.Context, strm SRPCPeerNet_HostStream) {
	for {
		in, err := strm.Recv()
		if err != nil {
			return
		}
		event := in.GetServer()
		if event == nil {
			continue
		}

		// Tell the lobby of a setup's result and of a rebuilt mod.
		if result := event.GetServiceApplied(); result != nil {
			select {
			case h.applied <- result:
			case <-ctx.Done():
				return
			}
		}
		if event.GetStarted().GetReloaded() {
			select {
			case h.reloaded <- struct{}{}:
			default:
			}
		}

		// Show the guests everything else.
		if line := event.GetChat(); line != nil {
			h.guests.chat.Add(line)
		}
		h.guests.screens.Handle(event)
		h.guests.controllers.Follow(event)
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

// serveGuests forwards guests to the server on port and serves them what they
// see from guests, until ctx ends or the returned call stops taking them.
func (s *Service) serveGuests(ctx context.Context, port int, guests *sessionServer, send func(*HostEvent)) (func(), error) {
	mux := srpc.NewMux()
	if err := SRPCRegisterSession(mux, guests); err != nil {
		return nil, err
	}
	if err := controllers.SRPCRegisterControllerFeed(mux, &feedServer{hub: guests.controllers}); err != nil {
		return nil, err
	}
	return s.node.GetBus().AddController(ctx, &hosting{
		ctx:         ctx,
		bus:         s.node.GetBus(),
		local:       s.local,
		session:     guests.session,
		target:      &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port},
		send:        send,
		sessions:    srpc.NewServer(mux),
		controllers: guests.controllers,
	}, nil)
}

// Join links to the session the code names and serves it to the local game
// on a loopback port until the game leaves or the call ends.
func (s *Service) Join(req *JoinRequest, strm SRPCPeerNet_JoinStream) error {
	// Read the code and wait for the local peer.
	ctx := strm.Context()
	code, err := ParseJoinCode(req.GetCode())
	if err != nil {
		return err
	}
	if err := s.awaitLinkable(ctx); err != nil {
		return err
	}

	// Send each event whole, since the join and its content both send.
	var sending sync.Mutex
	send := func(event *JoinEvent) error {
		sending.Lock()
		defer sending.Unlock()
		return strm.Send(event)
	}

	// Link to the host, then send the mods' content before the address, so
	// the game mounts the content before it starts.
	client, err := s.linkHost(ctx, code, req.GetLobby(), send)
	if err != nil {
		return err
	}
	defer client.Close()
	host := NewSRPCSessionClient(s.callHost(code.Host, SessionProtocolID))
	if err := passContent(ctx, host, code.Session, send); err != nil {
		return err
	}
	if err := send(&JoinEvent{Body: &JoinEvent_Address{Address: client.Address()}}); err != nil {
		return err
	}

	// Stream what the player sees while the game plays, and feed the player's
	// controllers while the host's mods watch them.
	playing, stop := context.WithCancel(ctx)
	defer stop()
	if req.GetSteamId() != 0 {
		go s.watch(playing, host, &WatchRequest{Session: code.Session, SteamId: req.GetSteamId()}, send)
	}
	go controllers.FeedHost(playing, controllers.NewSRPCControllerFeedClient(s.callHost(code.Host, controllers.FeedProtocolID)), nil)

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

// linkHost links to the host the code names and waits for it to accept the
// session, reporting each step meanwhile and ending at the deadline with its
// cause.
func (s *Service) linkHost(ctx context.Context, code JoinCode, lobby bool, send func(*JoinEvent) error) (*gamelink.Client, error) {
	// Follow the host's presence until the join links or fails.
	found := newPresence()
	follow, stop := context.WithCancel(ctx)
	defer stop()
	go found.follow(follow, s.node.GetBus(), s.local, code.Host)

	// Dial the host, reporting each step.
	return awaitLink(ctx, s.admission, found, joinDeadline, lobby, func(ctx context.Context) (*gamelink.Client, error) {
		return gamelink.Dial(ctx, s.node.GetBus(), GameProtocolID, s.local, code.Host, code.Session)
	}, send)
}

// callHost returns a client whose calls each open a stream of the protocol to
// host.
func (s *Service) callHost(host peer.ID, id protocol.ID) srpc.Client {
	return srpc.NewClient(stream_srpc.NewOpenStreamFunc(s.node.GetBus(), id, s.local, host, 0))
}

// passContent fetches the mods' content from the host and sends it on. Without
// the content the game still plays a stock map, drawing the mods' resources as
// errors, but a host that sends a file outside an addon ends the join.
func passContent(ctx context.Context, host SRPCSessionClient, secret uint64, send func(*JoinEvent) error) error {
	files, err := FetchContent(ctx, host, secret, nil)
	switch {
	case errors.Is(err, errContentName):
		return err
	case err != nil:
		return nil
	}
	return sendContent(files, func(part *ContentPart) error {
		return send(&JoinEvent{Body: &JoinEvent_Content{Content: part}})
	})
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
