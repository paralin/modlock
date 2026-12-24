package main

import (
	"context"
	"io"
	"net/url"
	"strconv"
	"sync"
	"testing/fstest"

	"github.com/aperturerobotics/cli"
	modcli "github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/account"
	"github.com/paralin/modlock/cmd/modlock/internal/background"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/peernet"
	"github.com/paralin/modlock/project"
	modpublish "github.com/paralin/modlock/publish"
	"github.com/paralin/modlock/session"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/pkg/errors"
	"github.com/s4wave/spacewave/net/peer"
)

// observeHosting captures guest interfaces before a shared session starts.
// Local sessions leave the event stream untouched.
func observeHosting(c *cli.Context, out *output.Printer) *hostFeed {
	if !c.Bool("host") && !c.Bool("lobby") {
		return nil
	}
	feed := newHostFeed()
	out.Tap(feed.observe)
	return feed
}

// hostSession serves running to guests until the command ends, and sends the
// daemon each player's interface and chat from feed, and the content addons
// of the mods built at mods, which guests mount. With --lobby it asks for a
// Hyperline lobby and prints its link, or why it cannot open; with --host it
// prints the join code.
// The server itself reports each player who joins or leaves. Hosting is
// optional: when it cannot start, the session keeps running for this PC alone.
func hostSession(c *cli.Context, out *output.Printer, running server, feed *hostFeed, mods []string) {
	// Only a game server can take guests.
	if game, ok := running.(*session.Session); !ok || game.WithoutGame {
		out.Mark(output.Warning, "guests join only a game server, not the sandbox")
		return
	}

	// Use the first mod's metadata for the lobby, as play selects its map.
	var lobby *peernet.LobbyRequest
	if c.Bool("lobby") {
		manifest, err := project.ReadManifest(mods[0])
		if err != nil {
			out.Mark(output.Warning, "hosting is off: "+err.Error())
			return
		}
		lobby = &peernet.LobbyRequest{ModName: manifest.GetName(), Version: manifest.GetVersion()}
	}

	// Ask the daemon to host the server's port.
	client, err := background.Connect(c.Context, out.Version)
	if err != nil {
		out.Mark(output.Warning, "hosting is off: "+err.Error())
		return
	}
	defer client.Close()
	stream, err := peernet.NewSRPCPeerNetClient(client.RPC()).Host(c.Context)
	if err == nil {
		start := &peernet.HostRequest{Port: uint32(c.Uint("port")), Lobby: lobby, Mods: mods}
		err = stream.Send(&peernet.HostInput{Body: &peernet.HostInput_Start{Start: start}})
	}
	if err != nil {
		out.Mark(output.Warning, "hosting is off: "+err.Error())
		return
	}
	go feed.send(c.Context, stream)

	// Print each change until the session ends.
	shown := &hostOutput{out: out, byCode: c.Bool("host")}
	for {
		event, err := stream.Recv()
		if err != nil {
			if c.Context.Err() == nil {
				out.Mark(output.Warning, "hosting stopped: "+err.Error())
			}
			return
		}
		if setup := event.GetSetup(); setup != nil {
			session := running.(*session.Session)
			setup = setup.CloneVT()
			setup.Path = mods[0]
			if err := session.SetService(c.Context, setup); err != nil {
				out.Mark(output.Warning, "lobby settings could not be applied: "+err.Error())
			}
		}
		if frames := event.GetControllers(); frames != nil {
			if err := running.(*session.Session).Controllers(c.Context, frames); err != nil {
				return
			}
		}
		shown.show(event)
	}
}

// hostOutput prints a hosted session's join code and lobby as they change.
type hostOutput struct {
	// out prints the lines.
	out *output.Printer
	// byCode is true with --host, which prints the join code. A lobby alone
	// keeps it to itself, since a join code needs a direct connection
	// between the PCs and a lobby does not.
	byCode bool
	// url is the open lobby's page, once one opened.
	url string
	// reconnecting is true while the lobby's socket is down.
	reconnecting bool
	// hosting is the state --json reports.
	hosting modcli.Hosting
}

// show prints what event changed, or with --json reports where hosting stands.
func (o *hostOutput) show(event *peernet.HostEvent) {
	// Keep machine output on the protobuf event stream.
	if o.out.JSON {
		o.report(event)
		return
	}

	// Print the join code if friends join by it.
	if code := event.GetJoinCode(); code != "" {
		if o.byCode {
			o.out.Mark(output.Live, "hosting; on the other PC run: modlock join "+code)
		}
		return
	}
	if paused, ok := event.GetBody().(*peernet.HostEvent_Paused); ok {
		if paused.Paused != "" {
			o.out.Mark(output.Warning, "hosting paused: "+paused.Paused)
		} else {
			o.out.Mark(output.Live, "hosting resumed")
		}
		return
	}
	lobby := event.GetLobby()
	if lobby == nil {
		return
	}

	// Print the lobby's link, or why there is none.
	switch state := lobby.GetState().(type) {
	case *peernet.LobbyState_Url:
		switch {
		case state.Url == o.url:
			o.out.Mark(output.Live, "lobby: back")
		case o.url != "":
			o.out.Mark(output.Warning, "lobby closed: the connection to hyperline.gg was lost")
			fallthrough
		default:
			o.out.Mark(output.Live, "hosting at "+state.Url)
			o.out.Mark(output.Next, "friends join from this page in the Hyperline desktop, or run: modlock join "+state.Url)
		}
		o.url, o.reconnecting = state.Url, false
	case *peernet.LobbyState_Reconnecting:
		if !o.reconnecting {
			o.out.Mark(output.Retrying, "lobby: reconnecting")
		}
		o.reconnecting = true
	case *peernet.LobbyState_Refused:
		o.out.Mark(output.Warning, state.Refused)
		o.noCode()
	case *peernet.LobbyState_SignedOut:
		// Print nothing: the admission reads the same sign-in, so the
		// hosting paused line already names modlock login, and a join code
		// needs the sign-in too.
	}
}

// noCode says how else friends can join while the lobby cannot open, unless
// the join code is already shown.
func (o *hostOutput) noCode() {
	if !o.byCode {
		o.out.Mark(output.Next, "to let friends join by code meanwhile, play with --host as well; they can join by code only over a direct connection")
	}
}

// report emits a Hosting event with the join code and the lobby's state after
// event. A lobby state the event does not change stays as it was.
func (o *hostOutput) report(event *peernet.HostEvent) {
	// Take the code or the lobby's new state.
	if code := event.GetJoinCode(); code != "" {
		o.hosting.JoinCode = code
	}
	if paused, ok := event.GetBody().(*peernet.HostEvent_Paused); ok {
		o.hosting.Paused = paused.Paused
	}
	switch state := event.GetLobby().GetState().(type) {
	case *peernet.LobbyState_Url:
		o.hosting.Lobby = &modcli.Hosting_LobbyUrl{LobbyUrl: state.Url}
	case *peernet.LobbyState_Reconnecting:
		o.hosting.Lobby = &modcli.Hosting_Reconnecting{Reconnecting: true}
	case *peernet.LobbyState_Refused:
		o.hosting.Lobby = &modcli.Hosting_Unlisted{Unlisted: state.Refused}
	case *peernet.LobbyState_SignedOut:
		o.hosting.Lobby = &modcli.Hosting_Unlisted{Unlisted: "sign in with modlock login to list it on hyperline.gg"}
	}

	// Report once the code is known, since players join by it or the lobby.
	if o.hosting.JoinCode != "" {
		o.out.Emit(&modcli.Event{Body: &modcli.Event_Hosting{Hosting: o.hosting.CloneVT()}})
	}
}

// hostFeed keeps every player's interface from the session's first event, so
// a daemon that starts hosting later gets the whole state, then each change
// and each chat line.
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
func (f *hostFeed) observe(event *modcli.Event) {
	// Take only the events that change what a guest sees.
	host := event.GetHost()
	if host.GetJoined() == nil && host.GetLeft() == nil && host.GetUi() == nil && host.GetChat() == nil &&
		host.GetStarted() == nil && host.GetServiceApplied() == nil && host.GetControllersWanted() == nil && host.GetPaused() == nil {
		return
	}

	// Keep the state, and queue the change once sending.
	f.mu.Lock()
	defer f.mu.Unlock()
	f.screens.Handle(host)
	if host.GetControllersWanted() != nil {
		f.wanted = host
	}
	if f.sending {
		f.queue = append(f.queue, host)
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

// send sends the daemon the whole state, then each change, until ctx ends or
// the stream fails.
func (f *hostFeed) send(ctx context.Context, stream peernet.SRPCPeerNet_HostClient) {
	// Start from the state so far.
	f.mu.Lock()
	f.queue, f.sending = f.screens.Snapshot(), true
	if f.wanted != nil {
		f.queue = append(f.queue, f.wanted)
	}
	f.signal()
	f.mu.Unlock()
	defer f.stop()

	// Send each batch as it arrives.
	for {
		select {
		case <-ctx.Done():
			return
		case <-f.wake:
		}
		f.mu.Lock()
		batch := f.queue
		f.queue = nil
		f.mu.Unlock()
		for _, event := range batch {
			if stream.Send(&peernet.HostInput{Body: &peernet.HostInput_Server{Server: event}}) != nil {
				return
			}
		}
	}
}

// stop drops the queue once nothing sends it.
func (f *hostFeed) stop() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queue, f.sending = nil, false
}

// joinCommand joins a session another PC hosts and launches Deadlock into it.
func joinCommand(out *output.Printer) *cli.Command {
	return &cli.Command{
		Name:      "join",
		Usage:     "join a session another PC hosts with modlock play --host or --lobby, by its join code or lobby link, and launch Deadlock into it",
		ArgsUsage: "CODE|LINK",
		Flags: append([]cli.Flag{
			&cli.BoolFlag{Name: "no-game", Usage: "only serve the session; join it yourself with the console line"},
			&cli.StringFlag{Name: "origin", Value: modpublish.DefaultOrigin, Usage: "the Hyperline service whose lobby links join takes"},
		}, interfaceFlags...),
		Action: func(c *cli.Context) error {
			// Read the code, or the lobby link that names it.
			arg := c.Args().First()
			if arg == "" {
				return errors.New("pass the join code or lobby link modlock play printed")
			}
			out.Header("join", arg)
			req, err := joinRequest(c.Context, arg, c.String("origin"))
			if err != nil {
				return err
			}

			// Ask the daemon to join, streaming this player's screen.
			steam, steamErr := session.FindSteam()
			if steamErr == nil && c.Uint("ui-port") != 0 {
				req.SteamId = steam.Account()
			}
			client, err := background.Connect(c.Context, out.Version)
			if err != nil {
				return err
			}
			defer client.Close()
			stream, err := peernet.NewSRPCPeerNetClient(client.RPC()).Join(c.Context, req)
			if err != nil {
				return err
			}

			// Follow the join's steps, then take the mods' content, mount it
			// with this player's interfaces, launch the game at the endpoint,
			// and hold until it leaves. A daemon from before the steps sends
			// none, so its join shows only this first line until it links.
			out.Mark(output.Working, "joining…")
			mirror := session.NewMirror()
			content := fstest.MapFS{}
			for {
				event, err := stream.Recv()
				switch {
				case c.Context.Err() != nil:
					return nil
				case errors.Is(err, io.EOF):
					out.Mark(output.Left, "left")
					return nil
				case err != nil:
					return err
				}
				switch body := event.GetBody().(type) {
				case *peernet.JoinEvent_Step:
					out.Mark(joinStepLine(body.Step))
				case *peernet.JoinEvent_Failed:
					return errors.New(body.Failed.GetMessage())
				case *peernet.JoinEvent_Content:
					file := content[body.Content.GetPath()]
					if file == nil {
						file = &fstest.MapFile{Mode: 0o644}
						content[body.Content.GetPath()] = file
					}
					file.Data = append(file.Data, body.Content.GetData()...)
				case *peernet.JoinEvent_Address:
					if steamErr == nil {
						defer mountGuest(c, out, steam, mirror, content)()
					}
					launchGuest(c, out, body.Address)
				case *peernet.JoinEvent_Arrived:
					out.Mark(output.Done, "joined")
				case *peernet.JoinEvent_Screen:
					mirror.Apply(body.Screen.GetChanges(), body.Screen.GetReset_(), body.Screen.GetPaused())
				case *peernet.JoinEvent_Chat:
					out.Host(&control.HostEvent{Body: &control.HostEvent_Chat{Chat: body.Chat}})
				}
			}
		},
	}
}

// joinStepLine returns the line that tells a joiner what the join waits for
// at step.
func joinStepLine(step peernet.JoinStep) (output.Mark, string) {
	switch step {
	case peernet.JoinStep_JOIN_STEP_SIGNING_IN:
		return output.Working, "signing this PC in…"
	case peernet.JoinStep_JOIN_STEP_FINDING_HOST:
		return output.Working, "waiting for the host's PC to answer…"
	case peernet.JoinStep_JOIN_STEP_CONNECTING:
		return output.Working, "the host's PC answered; connecting the two PCs…"
	case peernet.JoinStep_JOIN_STEP_LINKED:
		return output.Live, "connected; getting the mods' content…"
	default:
		return output.Working, "joining…"
	}
}

// joinRequest returns the join of the session arg names: a code modlock play
// printed, or the link of a dev lobby at origin, whose host session the
// service names to a member. The saved sign-in goes only to origin.
func joinRequest(ctx context.Context, arg, origin string) (*peernet.JoinRequest, error) {
	// Take a join code as it is.
	link, err := url.Parse(arg)
	if err != nil || link.Scheme == "" {
		return &peernet.JoinRequest{Code: arg}, nil
	}
	lobby := link.Query().Get("lobby")
	if link.Scheme+"://"+link.Host != origin || lobby == "" {
		return nil, errors.Errorf("a lobby link is a lobby page on %s", origin)
	}

	// Ask the service for the lobby's host session.
	service, err := account.Service(origin)
	if err != nil {
		return nil, err
	}
	host, err := service.JoinDevLobby(ctx, lobby)
	if err != nil {
		return nil, err
	}
	id, err := peer.IDB58Decode(host.GetPeerId())
	if err != nil {
		return nil, errors.Wrap(err, "read the lobby's host")
	}
	return &peernet.JoinRequest{Code: peernet.JoinCode{Host: id, Session: host.GetSecret()}.String(), Lobby: true}, nil
}

// launchGuest launches Deadlock into address, or names the console line that
// joins it when the guest joins by hand.
func launchGuest(c *cli.Context, out *output.Printer, address string) {
	// Steam cannot connect a game that is already running, so name the line.
	if c.Bool("no-game") {
		out.Mark(output.Live, "in a running game's console, enter: connect "+address)
		return
	}

	// Launch the game, which connects once it starts.
	steam, err := session.FindSteam()
	if err == nil {
		err = steam.LaunchDeadlock(c.Context, "-console", "-condebug", "+connect", address)
	}
	if err != nil {
		out.Mark(output.Warning, err.Error()+"; in a running game's console, enter: connect "+address)
	}
}

// mountGuest mounts the host's mods' content in the player's game and serves
// mirror to it as their interfaces, and returns the call that stops both.
// With the interfaces off it mounts only the content. A game already running
// loads neither until it restarts.
func mountGuest(c *cli.Context, out *output.Printer, steam *session.Steam, mirror *session.Mirror, content fstest.MapFS) func() {
	// Find the game before mounting any guest content.
	gameDir, err := steam.Deadlock()
	if err != nil {
		out.Mark(output.Warning, "mod content and interfaces are off: "+err.Error())
		return func() {}
	}
	iface := session.Interface{GameDir: gameDir, Content: content, Screen: mirror.Screen, Events: out.Host}
	if port := c.Uint("ui-port"); port != 0 {
		renderer, err := readRenderer(c.Context)
		if err != nil {
			out.Mark(output.Warning, "mod interfaces are off: "+err.Error())
		} else {
			iface.Address, iface.Relay, iface.Renderer = "127.0.0.1:"+strconv.Itoa(int(port)), c.String("ui-relay"), renderer
		}
	}
	return session.StartInterface(iface).Stop
}
