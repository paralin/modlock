package play

import (
	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/background"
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
			setup = setup.CloneVT()
			setup.Path = mods[0]
			if err := game.SetService(c.Context, setup); err != nil {
				out.Mark(output.Warning, "lobby settings could not be applied: "+err.Error())
			}
		}
		if frames := event.GetControllers(); frames != nil {
			if game.Controllers(c.Context, frames) != nil {
				return
			}
		}
		shown.show(event)
	}
}
