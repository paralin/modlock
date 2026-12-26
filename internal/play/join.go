package play

import (
	"context"
	"io"
	"net/url"
	"testing/fstest"

	"github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/internal/daemon"
	"github.com/paralin/modlock/internal/report"
	"github.com/paralin/modlock/peernet"
	"github.com/paralin/modlock/publish"
	"github.com/paralin/modlock/session"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/pkg/errors"
	"github.com/s4wave/spacewave/net/peer"
)

// JoinOptions describes a guest's join.
type JoinOptions struct {
	// Target is the join code, or the link of a lobby on Service.
	Target string
	// NoGame leaves the player's game for them to start.
	NoGame bool
	// Interface says how the game reads the mods' interfaces.
	Interface Interface
	// Service names a lobby's host to its members.
	Service *publish.Hyperline
	// Connect connects to this PC's daemon, which joins the session.
	Connect func(ctx context.Context) (*daemon.Client, error)
}

// guest is one Join.
type guest struct {
	JoinOptions
	// send receives every report.
	send report.Func
	// steam is the player's Steam, or nil when noSteam says why it is missing.
	steam   interface {
		Deadlock() (string, error)
		LaunchDeadlock(context.Context, ...string) error
	}
	noSteam error
	// mirror follows the player's screen on the host.
	mirror *session.Mirror
	// content is the mods' content, which arrives in pieces before the
	// server's address.
	content fstest.MapFS
	// mounted is what the player's game shows of the mods, once mounted.
	mounted *session.Served
}

// Join joins the session another PC hosts, launches the player's game into it
// and holds until the session or ctx ends, sending its progress to send.
func Join(ctx context.Context, options JoinOptions, send report.Func) error {
	// Read the code, or the lobby link that names it.
	request, err := joinRequest(ctx, options.Target, options.Service)
	if err != nil {
		return err
	}
	g := &guest{JoinOptions: options, send: send, mirror: session.NewMirror(), content: fstest.MapFS{}}
	if found, err := session.FindSteam(); err != nil {
		g.noSteam = err
	} else {
		g.steam = found
		if options.Interface.Port != 0 {
			request.SteamId = found.Account()
		}
	}

	// Ask the daemon to join.
	client, err := options.Connect(ctx)
	if err != nil {
		return err
	}
	defer client.Close()
	stream, err := peernet.NewSRPCPeerNetClient(client.RPC()).Join(ctx, request)
	if err != nil {
		return err
	}

	// Follow the session. A daemon from before the steps sends none, so its
	// join shows only this line until it links.
	send(report.Note(report.Wait, joinStep(peernet.JoinStep_JOIN_STEP_UNSPECIFIED)))
	defer g.unmount()
	for {
		event, err := stream.Recv()
		if ctx.Err() != nil {
			return nil
		}
		if errors.Is(err, io.EOF) {
			send(report.Note(report.Leave, "left"))
			return nil
		}
		if err != nil {
			return err
		}
		if err := g.follow(ctx, event); err != nil {
			return err
		}
	}
}

// follow takes one event of the join. It fails when the join did.
func (g *guest) follow(ctx context.Context, event *peernet.JoinEvent) error {
	switch body := event.GetBody().(type) {
	case *peernet.JoinEvent_Step:
		mark := report.Wait
		if body.Step == peernet.JoinStep_JOIN_STEP_LINKED {
			mark = report.Ready
		}
		g.send(report.Note(mark, joinStep(body.Step)))
	case *peernet.JoinEvent_Failed:
		return errors.New(body.Failed.GetMessage())
	case *peernet.JoinEvent_Content:
		file := g.content[body.Content.GetPath()]
		if file == nil {
			file = &fstest.MapFile{Mode: 0o644}
			g.content[body.Content.GetPath()] = file
		}
		file.Data = append(file.Data, body.Content.GetData()...)
	case *peernet.JoinEvent_Address:
		g.mount(ctx)
		g.launch(ctx, body.Address)
	case *peernet.JoinEvent_Arrived:
		g.send(report.Note(report.Good, "joined"))
	case *peernet.JoinEvent_Screen:
		g.mirror.Apply(body.Screen.GetChanges(), body.Screen.GetReset_(), body.Screen.GetPaused())
	case *peernet.JoinEvent_Chat:
		g.host(&control.HostEvent{Body: &control.HostEvent_Chat{Chat: body.Chat}})
	}
	return nil
}

// host reports one event of the session.
func (g *guest) host(event *control.HostEvent) {
	g.send(report.Event(&cli.Event{Body: &cli.Event_Host{Host: event}}))
}

// mount mounts the mods' content in the player's game, and serves the player's
// screen to it unless interfaces are off. A game already running loads neither
// until it restarts.
func (g *guest) mount(ctx context.Context) {
	// Find the game, before anything mounts in it.
	g.unmount()
	if g.noSteam != nil {
		return
	}
	dir, err := g.steam.Deadlock()
	if err != nil {
		g.send(report.Note(report.Warn, "mod content and interfaces are off: "+err.Error()))
		return
	}

	// Mount the content, with the interfaces when the renderer is there.
	shown := session.Interface{GameDir: dir, Content: g.content, Screen: g.mirror.Screen, Events: g.host}
	if port := g.Interface.Port; port != 0 {
		renderer, err := readRenderer(ctx)
		if err != nil {
			g.send(report.Note(report.Warn, "mod interfaces are off: "+err.Error()))
		} else {
			shown.Address, shown.Relay, shown.Renderer = loopback(int(port)), g.Interface.Relay, renderer
		}
	}
	g.mounted = session.StartInterface(shown)
}

// unmount takes the mods out of the player's game.
func (g *guest) unmount() {
	if g.mounted != nil {
		g.mounted.Stop()
		g.mounted = nil
	}
}

// launch launches the player's game into address, or names the console line
// that joins it. Steam cannot connect a game that is already running.
func (g *guest) launch(ctx context.Context, address string) {
	// Name the line when the player starts the game.
	line := "in a running game's console, enter: connect " + address
	if g.NoGame {
		g.send(report.Note(report.Ready, line))
		return
	}

	// Launch it.
	err := g.noSteam
	if err == nil {
		err = g.steam.LaunchDeadlock(ctx, "-console", "-condebug", "+connect", address)
	}
	if err != nil {
		g.send(report.Note(report.Warn, err.Error()+"; "+line))
	}
}

// joinStep tells a joiner what the join waits for at step.
func joinStep(step peernet.JoinStep) string {
	switch step {
	case peernet.JoinStep_JOIN_STEP_SIGNING_IN:
		return "signing this PC in…"
	case peernet.JoinStep_JOIN_STEP_FINDING_HOST:
		return "waiting for the host's PC to answer…"
	case peernet.JoinStep_JOIN_STEP_CONNECTING:
		return "the host's PC answered; connecting the two PCs…"
	case peernet.JoinStep_JOIN_STEP_LINKED:
		return "connected; getting the mods' content…"
	default:
		return "joining…"
	}
}

// joinRequest returns the join of the session that target names: a code, or
// the link of a lobby on service, which names the host's session to a member.
// The saved sign-in goes only to that service.
func joinRequest(ctx context.Context, target string, service *publish.Hyperline) (*peernet.JoinRequest, error) {
	// Take a join code as it is.
	link, err := url.Parse(target)
	if err != nil || link.Scheme == "" {
		return &peernet.JoinRequest{Code: target}, nil
	}
	lobby := link.Query().Get("lobby")
	if link.Scheme+"://"+link.Host != service.Origin || lobby == "" {
		return nil, errors.Errorf("a lobby link is a lobby page on %s", service.Origin)
	}

	// Ask the service for the lobby's host session.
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
