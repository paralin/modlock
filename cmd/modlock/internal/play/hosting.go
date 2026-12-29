package play

import (
	"context"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/background"
	"github.com/paralin/modlock/cmd/modlock/internal/daemon"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/peernet"
	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/session"
)

// host serves game to guests until the command ends, and sends the daemon each
// player's interface and chat from feed, and the content addons of the mods
// built at mods, which guests mount. With --lobby it asks for a Hyperline
// lobby and prints its link, or why it cannot open; with --host it prints the
// join code. The server itself reports each player who joins or leaves.
// Hosting is optional: when it cannot start, the session keeps running for
// this PC alone.
func host(c *cli.Context, out *output.Printer, game *session.Session, feed *hostFeed, mods []string) {
	// Only a game server can take guests.
	if game == nil || game.WithoutGame {
		out.Mark(output.Warning, "guests join only a game server, not the sandbox")
		return
	}

	// Ask the daemon to host the server's port.
	client, stream, err := openHosting(c, out.Version, mods)
	if err != nil {
		out.Mark(output.Warning, "hosting is off: "+err.Error())
		return
	}
	defer client.Close()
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
		if !relay(c.Context, out, game, event, mods[0]) {
			return
		}
		shown.show(event)
	}
}

// openHosting asks the daemon of release version to host this PC's server with
// the mods built at mods, and with --lobby to open a lobby for it. The caller
// closes the client.
func openHosting(c *cli.Context, version string, mods []string) (*daemon.Client, peernet.SRPCPeerNet_HostClient, error) {
	// Use the first mod's metadata for the lobby, as play selects its map.
	start := &peernet.HostRequest{Port: uint32(c.Uint("port")), Mods: mods}
	if c.Bool("lobby") {
		manifest, err := project.ReadManifest(mods[0])
		if err != nil {
			return nil, nil, err
		}
		start.Lobby = &peernet.LobbyRequest{ModName: manifest.GetName(), Version: manifest.GetVersion()}
	}

	// Start hosting through the daemon.
	client, err := background.Connect(c.Context, version)
	if err != nil {
		return nil, nil, err
	}
	stream, err := peernet.NewSRPCPeerNetClient(client.RPC()).Host(c.Context)
	if err == nil {
		err = stream.Send(&peernet.HostInput{Body: &peernet.HostInput_Start{Start: start}})
	}
	if err != nil {
		_ = client.Close()
		return nil, nil, err
	}
	return client, stream, nil
}

// relay gives game's server the lobby settings of the mod built at mod and the
// guests' controllers that event holds. It returns false once the server takes
// no more.
func relay(ctx context.Context, out *output.Printer, game *session.Session, event *peernet.HostEvent, mod string) bool {
	if setup := event.GetSetup(); setup != nil {
		setup = setup.CloneVT()
		setup.Path = mod
		if err := game.SetService(ctx, setup); err != nil {
			out.Mark(output.Warning, "lobby settings could not be applied: "+err.Error())
		}
	}
	frames := event.GetControllers()
	return frames == nil || game.Controllers(ctx, frames) == nil
}
