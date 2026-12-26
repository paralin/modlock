package play

import (
	"context"
	"sync"

	"github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/controllers"
	"github.com/paralin/modlock/internal/report"
	"github.com/paralin/modlock/peernet"
	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/session"
	"github.com/paralin/modlock/src/host_app/control"
	pb "github.com/paralin/modlock/src/wasm/controllers"
)

// sharing follows a game's events for those who need them from the first one:
// the guests' screens and the player's controllers.
type sharing struct {
	*Options
	// send receives how hosting goes.
	send report.Func
	// feed keeps the players' interfaces for guests, or is nil when nobody may
	// join.
	feed *hostFeed
	// hub binds this PC's controllers to its player. It sends nothing until
	// feedLocal opens a feed.
	hub *controllers.Hub
	// queued holds the controllers' frames for the server. The hub sends under
	// its lock, so another goroutine hands them on.
	queued chan *pb.ControllerFrames
}

// newSharing returns the sharing of a game that runs until ctx ends.
func newSharing(ctx context.Context, options *Options, send report.Func) *sharing {
	// Keep the players' interfaces when guests may join.
	s := &sharing{Options: options, send: send, queued: make(chan *pb.ControllerFrames, 16)}
	if options.ByCode || options.Lobby {
		s.feed = newHostFeed()
	}

	// Follow the player's connection.
	s.hub = controllers.NewHub(func(frames *pb.ControllerFrames) {
		select {
		case s.queued <- frames:
		case <-ctx.Done():
		}
	})
	return s
}

// observe follows one event of the game.
func (s *sharing) observe(event *control.HostEvent) {
	if s == nil {
		return
	}
	s.hub.Follow(event)
	if s.feed != nil {
		s.feed.observe(event)
	}
}

// feedLocal feeds this PC's controllers to the player of game while its mods
// watch them, until ctx ends.
func (s *sharing) feedLocal(ctx context.Context, game *session.Session) {
	go controllers.FeedLocal(ctx, s.hub, nil)
	for {
		select {
		case frames := <-s.queued:
			if game.Controllers(ctx, frames) != nil {
				return
			}
		case <-ctx.Done():
			return
		}
	}
}

// host asks the daemon to let guests into game, and reports the join code and
// the lobby as they change. It returns when ctx ends or hosting stops, after
// saying why. The game runs on for this PC alone.
func (s *sharing) host(ctx context.Context, game *session.Session) {
	// Ask the daemon.
	client, err := s.Connect(ctx)
	if err != nil {
		s.warn(ctx, "hosting is off: ", err)
		return
	}
	defer client.Close()
	stream, err := s.openHost(ctx, peernet.NewSRPCPeerNetClient(client.RPC()))
	if err != nil {
		s.warn(ctx, "hosting is off: ", err)
		return
	}
	go s.feed.send(ctx, stream)

	// Follow it.
	state := hosting{byCode: s.ByCode}
	for {
		event, err := stream.Recv()
		if err != nil {
			s.warn(ctx, "hosting stopped: ", err)
			return
		}
		if err := s.serve(ctx, game, event); err != nil {
			return
		}
		var reports []report.Report
		state, reports = state.next(event)
		for _, one := range reports {
			s.send(one)
		}
	}
}

// warn reports why hosting ended, unless ctx ended it.
func (s *sharing) warn(ctx context.Context, what string, err error) {
	if ctx.Err() == nil {
		s.send(report.Note(report.Warn, what+err.Error()))
	}
}

// openHost asks the daemon's peer to host the server's port with the mods'
// content, which guests mount. A lobby shows the first mod, whose map the
// server starts.
func (s *sharing) openHost(ctx context.Context, peer peernet.SRPCPeerNetClient) (peernet.SRPCPeerNet_HostClient, error) {
	// Describe the session.
	start := &peernet.HostRequest{Port: uint32(s.Port), Mods: s.built()}
	if s.Lobby {
		manifest, err := project.ReadManifest(start.GetMods()[0])
		if err != nil {
			return nil, err
		}
		start.Lobby = &peernet.LobbyRequest{ModName: manifest.GetName(), Version: manifest.GetVersion()}
	}

	// Start it.
	stream, err := peer.Host(ctx)
	if err != nil {
		return nil, err
	}
	return stream, stream.Send(&peernet.HostInput{Body: &peernet.HostInput_Start{Start: start}})
}

// built returns the directories of the mods the game runs.
func (o *Options) built() []string {
	if o.Project != nil {
		return []string{o.Project.Output()}
	}
	return o.Mods
}

// serve passes what the daemon sends for the server to game: the settings of
// the lobby, and the frames of each player's controllers. It fails when the
// server is gone.
func (s *sharing) serve(ctx context.Context, game *session.Session, event *peernet.HostEvent) error {
	if setup := event.GetSetup(); setup != nil {
		setup = setup.CloneVT()
		setup.Path = s.built()[0]
		if err := game.SetService(ctx, setup); err != nil {
			s.warn(ctx, "lobby settings could not be applied: ", err)
		}
	}
	if frames := event.GetControllers(); frames != nil {
		return game.Controllers(ctx, frames)
	}
	return nil
}

// hosting is where a hosted session stands.
type hosting struct {
	// byCode is whether friends join by the code. A lobby alone keeps the code
	// to itself, because the code needs a direct connection between the PCs and
	// a lobby does not.
	byCode bool
	// code is what modlock join takes, once the daemon says it.
	code string
	// paused is why nobody can join now, or empty.
	paused string
	// lobby is the lobby's state, or nil while it opens.
	lobby *peernet.LobbyState
	// url is the page of the last lobby that opened, or empty.
	url string
}

// next returns where hosting stands after event, and its reports: lines for a
// person, and for a program the whole state once the code is known.
func (h hosting) next(event *peernet.HostEvent) (hosting, []report.Report) {
	// Follow the event.
	var reports []report.Report
	tell := func(mark report.Mark, text string) { reports = append(reports, report.Tell(mark, text)) }
	switch body := event.GetBody().(type) {
	case *peernet.HostEvent_JoinCode:
		if body.JoinCode != "" {
			h.code = body.JoinCode
			if h.byCode {
				tell(report.Ready, "hosting; on the other PC run: modlock join "+h.code)
			}
		}
	case *peernet.HostEvent_Paused:
		h.paused = body.Paused
		if h.paused != "" {
			tell(report.Warn, "hosting paused: "+h.paused)
		} else {
			tell(report.Ready, "hosting resumed")
		}
	case *peernet.HostEvent_Lobby:
		h.tellLobby(body.Lobby, tell)
		h.lobby = body.Lobby
		if url := body.Lobby.GetUrl(); url != "" {
			h.url = url
		}
	default:
		return h, nil
	}

	// A program reads the whole state after each change, once friends can join.
	if h.code != "" {
		reports = append(reports, report.Event(&cli.Event{Body: &cli.Event_Hosting{Hosting: h.event()}}))
	}
	return h, reports
}

// tellLobby tells a person what changed when the lobby moves to state: its
// link, or why there is none.
func (h hosting) tellLobby(state *peernet.LobbyState, tell func(report.Mark, string)) {
	switch body := state.GetState().(type) {
	case *peernet.LobbyState_Url:
		if body.Url == h.url {
			tell(report.Ready, "lobby: back")
			return
		}
		if h.url != "" {
			tell(report.Warn, "lobby closed: the connection to hyperline.gg was lost")
		}
		tell(report.Ready, "hosting at "+body.Url)
		tell(report.Hint, "friends join from this page in the Hyperline desktop, or run: modlock join "+body.Url)
	case *peernet.LobbyState_Reconnecting:
		if _, already := h.lobby.GetState().(*peernet.LobbyState_Reconnecting); !already {
			tell(report.Retry, "lobby: reconnecting")
		}
	case *peernet.LobbyState_Refused:
		tell(report.Warn, body.Refused)
		if !h.byCode {
			tell(report.Hint, "to let friends join by code meanwhile, play with --host as well; they can join by code only over a direct connection")
		}
	case *peernet.LobbyState_SignedOut:
		// Say nothing: the peer reads the same sign-in, so the line that
		// hosting paused already names modlock login.
	}
}

// event describes the state for a program.
func (h hosting) event() *cli.Hosting {
	event := &cli.Hosting{JoinCode: h.code, Paused: h.paused}
	switch state := h.lobby.GetState().(type) {
	case *peernet.LobbyState_Url:
		event.Lobby = &cli.Hosting_LobbyUrl{LobbyUrl: state.Url}
	case *peernet.LobbyState_Reconnecting:
		event.Lobby = &cli.Hosting_Reconnecting{Reconnecting: true}
	case *peernet.LobbyState_Refused:
		event.Lobby = &cli.Hosting_Unlisted{Unlisted: state.Refused}
	case *peernet.LobbyState_SignedOut:
		event.Lobby = &cli.Hosting_Unlisted{Unlisted: "sign in with modlock login to list it on hyperline.gg"}
	}
	return event
}

// hostFeed keeps every player's interface from the game's first event, so a
// daemon that starts hosting later gets the whole state, then each change and
// each chat line.
type hostFeed struct {
	// mu guards the fields below.
	mu sync.Mutex
	// screens holds every player's interface.
	screens *session.Screens
	// queue holds the events the daemon has yet to receive, once sending.
	queue []*control.HostEvent
	// wanted is the latest set of watched controllers, which a restarted
	// stream needs to read the right devices.
	wanted *control.HostEvent
	// sending is true once send took the state.
	sending bool
	// wake holds a token while queue may have events.
	wake chan struct{}
}

// newHostFeed returns a feed with no players.
func newHostFeed() *hostFeed {
	return &hostFeed{screens: session.NewScreens(0), wake: make(chan struct{}, 1)}
}

// observe follows the players, interfaces and chat in event.
func (f *hostFeed) observe(event *control.HostEvent) {
	// Take only the events that change what a guest sees.
	switch event.GetBody().(type) {
	case *control.HostEvent_Joined, *control.HostEvent_Left, *control.HostEvent_Ui, *control.HostEvent_Chat,
		*control.HostEvent_Started, *control.HostEvent_ServiceApplied, *control.HostEvent_ControllersWanted, *control.HostEvent_Paused:
	default:
		return
	}

	// Keep the state, and queue the change once sending.
	f.mu.Lock()
	defer f.mu.Unlock()
	f.screens.Handle(event)
	if event.GetControllersWanted() != nil {
		f.wanted = event
	}
	if f.sending {
		f.queue = append(f.queue, event)
		f.signal()
	}
}

// signal wakes send. Callers hold mu.
func (f *hostFeed) signal() {
	select {
	case f.wake <- struct{}{}:
	default:
	}
}

// begin queues the whole state for send.
func (f *hostFeed) begin() {
	// Start from the players, their interfaces and the watched controllers.
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queue, f.sending = f.screens.Snapshot(), true
	if f.wanted != nil {
		f.queue = append(f.queue, f.wanted)
	}
	f.signal()
}

// take empties the queue.
func (f *hostFeed) take() []*control.HostEvent {
	// Leave the next batch an empty queue.
	f.mu.Lock()
	defer f.mu.Unlock()
	batch := f.queue
	f.queue = nil
	return batch
}

// end drops the queue once nothing sends it.
func (f *hostFeed) end() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queue, f.sending = nil, false
}

// send sends the daemon the whole state, then each change, until ctx ends or
// the stream fails.
func (f *hostFeed) send(ctx context.Context, stream peernet.SRPCPeerNet_HostClient) {
	f.begin()
	defer f.end()
	for {
		select {
		case <-ctx.Done():
			return
		case <-f.wake:
		}
		for _, event := range f.take() {
			if stream.Send(&peernet.HostInput{Body: &peernet.HostInput_Server{Server: event}}) != nil {
				return
			}
		}
	}
}
