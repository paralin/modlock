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
		renderer, err := server.ReadRenderer(c.Context)
		if err != nil {
			out.Mark(output.Warning, "mod interfaces are off: "+err.Error())
		} else {
			iface.Address, iface.Relay, iface.Renderer = "127.0.0.1:"+strconv.Itoa(int(port)), c.String("ui-relay"), renderer
		}
	}
	return session.StartInterface(iface).Stop
}
