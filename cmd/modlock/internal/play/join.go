package play

import (
	"context"
	"io"
	"net/url"
	"strconv"
	"testing/fstest"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/account"
	"github.com/paralin/modlock/cmd/modlock/internal/background"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/cmd/modlock/internal/server"
	"github.com/paralin/modlock/peernet"
	modpublish "github.com/paralin/modlock/publish"
	"github.com/paralin/modlock/session"
	"github.com/paralin/modlock/source2/vconsole"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/pkg/errors"
	"github.com/s4wave/spacewave/net/peer"
)

// JoinCommand joins a session another PC hosts and launches Deadlock into it.
func JoinCommand(out *output.Printer) *cli.Command {
	return &cli.Command{
		Name:      "join",
		Usage:     "join a session another PC hosts with modlock play --host or --lobby, by its join code or lobby link, and launch Deadlock into it",
		ArgsUsage: "CODE|LINK",
		Flags: append([]cli.Flag{
			&cli.BoolFlag{Name: "no-game", Usage: "only serve the session; join it yourself with the console line"},
			&cli.StringFlag{Name: "origin", Value: modpublish.DefaultOrigin, Usage: "the Hyperline service whose lobby links join takes"},
			background.StopOnExitFlag,
		}, server.InterfaceFlags...),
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

			// Stop the daemon when the join ends, if asked; the client closes
			// before this cleanup runs.
			defer background.StopOnExit(c.Context, out, c.Bool("stop-daemon-on-exit"))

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

			// Follow the join until it ends.
			g := &guest{
				out:     out,
				noSteam: steamErr,
				launch:  !c.Bool("no-game"),
				uiPort:  c.Uint("ui-port"),
				uiRelay: c.String("ui-relay"),
				mirror:  session.NewMirror(),
				content: fstest.MapFS{},
			}
			if steamErr == nil {
				g.steam = steam
			}
			defer func() { g.served.Stop() }()
			return g.follow(c.Context, stream)
		},
	}
}

// gameLauncher finds and launches the installed game, as Steam does.
type gameLauncher interface {
	vconsole.Starter
	// Deadlock returns the game's install directory.
	Deadlock() (string, error)
}

// guest is this PC in a session another PC hosts.
type guest struct {
	out *output.Printer
	// steam launches this PC's game, or is nil with noSteam saying why there is
	// none.
	steam   gameLauncher
	noSteam error
	// launch launches the game into the session.
	launch bool
	// uiPort is the loopback port that serves the mods' interfaces, or zero to
	// serve none, and uiRelay the origin of the page the game reads them
	// through.
	uiPort  uint
	uiRelay string
	// mirror holds this player's interfaces, as the host's PC sends them.
	mirror *session.Mirror
	// content gathers the mods' content until the join has all of it.
	content fstest.MapFS
	// served is what the game loads of both, or nil before the join has an
	// address and when no game can load it.
	served *session.Served
}

// follow shows the join's steps, gathers the mods' content, enters the session
// at the endpoint, and holds until it ends or ctx does. A daemon from before
// the steps sends none, so its join shows only the first line until it links.
func (g *guest) follow(ctx context.Context, stream peernet.SRPCPeerNet_JoinClient) error {
	g.out.Mark(output.Working, "joining…")
	for {
		event, err := stream.Recv()
		switch {
		case ctx.Err() != nil:
			return nil
		case errors.Is(err, io.EOF):
			g.out.Mark(output.Left, "left")
			return nil
		case err != nil:
			return err
		}
		if err := g.handle(ctx, event); err != nil {
			return err
		}
	}
}

// handle takes one event of the join, and returns why the join failed when it
// did.
func (g *guest) handle(ctx context.Context, event *peernet.JoinEvent) error {
	switch body := event.GetBody().(type) {
	case *peernet.JoinEvent_Step:
		g.out.Mark(joinStepLine(body.Step))
	case *peernet.JoinEvent_Failed:
		return errors.New(body.Failed.GetMessage())
	case *peernet.JoinEvent_Content:
		// A file arrives in parts.
		file := g.content[body.Content.GetPath()]
		if file == nil {
			file = &fstest.MapFile{Mode: 0o644}
			g.content[body.Content.GetPath()] = file
		}
		file.Data = append(file.Data, body.Content.GetData()...)
	case *peernet.JoinEvent_Address:
		g.mount(ctx)
		g.enter(ctx, body.Address)
	case *peernet.JoinEvent_Arrived:
		g.out.Mark(output.Done, "joined")
	case *peernet.JoinEvent_Screen:
		g.mirror.Apply(body.Screen.GetChanges(), body.Screen.GetReset_(), body.Screen.GetPaused())
	case *peernet.JoinEvent_Chat:
		g.out.Host(&control.HostEvent{Body: &control.HostEvent_Chat{Chat: body.Chat}})
	}
	return nil
}

// mount mounts the mods' content in the player's game and serves their
// interfaces to it. With the interfaces off it mounts only the content. A game
// already running loads neither until it restarts.
func (g *guest) mount(ctx context.Context) {
	// Find the game before mounting any guest content.
	if g.steam == nil {
		return
	}
	gameDir, err := g.steam.Deadlock()
	if err != nil {
		g.out.Mark(output.Warning, "mod content and interfaces are off: "+err.Error())
		return
	}

	// Mount the content, with the interfaces unless they are off.
	iface := session.Interface{GameDir: gameDir, Content: g.content, Screen: g.mirror.Screen, Events: g.out.Host}
	if g.uiPort != 0 {
		renderer, err := server.ReadRenderer(ctx)
		if err != nil {
			g.out.Mark(output.Warning, "mod interfaces are off: "+err.Error())
		} else {
			iface.Address, iface.Relay, iface.Renderer = "127.0.0.1:"+strconv.Itoa(int(g.uiPort)), g.uiRelay, renderer
		}
	}
	g.served = session.StartInterface(iface)
}

// enter launches Deadlock into address, or names the console line that joins
// it when the guest joins by hand.
func (g *guest) enter(ctx context.Context, address string) {
	// Steam cannot connect a game that is already running, so name the line.
	line := "in a running game's console, enter: connect " + address
	if !g.launch {
		g.out.Mark(output.Live, line)
		return
	}

	// Launch the game, which connects once it starts.
	err := g.noSteam
	if err == nil {
		err = g.steam.LaunchDeadlock(ctx, session.JoinOptions(address)...)
	}
	if err != nil {
		g.out.Mark(output.Warning, err.Error()+"; "+line)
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
