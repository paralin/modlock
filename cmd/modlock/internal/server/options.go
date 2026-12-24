package server

import (
	"context"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/session"
	"github.com/pkg/errors"
)

// Flags configure the server and client of a session.
var Flags = append([]cli.Flag{
	&cli.UintFlag{Name: "port", Value: session.DefaultPort, Usage: "the server's UDP port"},
	&cli.BoolFlag{Name: "no-game", Usage: "run only the server; join it yourself"},
	&cli.BoolFlag{
		Name:  "sandbox",
		Usage: "run the mods without the game, with a stand-in player, even where the game runs",
	},
	&cli.BoolFlag{
		Name:  "sandbox-host",
		Usage: "like --sandbox, but in modlock-host, the game server's own program, which MODLOCK_HOST names",
	},
	&cli.BoolFlag{
		Name:  "vconsole",
		Usage: "open the game's developer console to Modlock; the game starts insecure and cannot join matchmaking until you restart it",
	},
	&cli.UintFlag{Name: "vconsole-port", Usage: "the game's developer console `PORT` with --vconsole, or 0 for a free one"},
}, InterfaceFlags...)

// InterfaceFlags configure how the game shows the mods' interfaces.
var InterfaceFlags = []cli.Flag{
	&cli.UintFlag{
		Name:  "ui-port",
		Value: session.DefaultInterfacePort,
		Usage: "the loopback port the game reads the mods' interfaces from; 0 turns them off",
	},
	&cli.StringFlag{
		Name:  "ui-relay",
		Value: session.DefaultRelay,
		Usage: "the origin of the https page the game reads the mods' interfaces through",
	},
}

// Options configure a session: what Flags choose, and the words for the mods.
type Options struct {
	// Port is the server's UDP port.
	Port uint
	// NoGame launches no game, only the server.
	NoGame bool
	// Sandbox runs the mods in the sandbox, with neither game nor server.
	Sandbox bool
	// SandboxHost runs the mods without the game in modlock-host.
	SandboxHost bool
	// VConsole opens the launched game's console, which starts it insecure.
	VConsole bool
	// VConsolePort is that console's port, or zero for a free one.
	VConsolePort uint
	// UIPort is the loopback port that serves the mods' interfaces, or zero to
	// serve none.
	UIPort uint
	// UIRelay is the origin of the page the game reads them through.
	UIRelay string
	// Forward is the origin that answers the mods' services, or empty.
	Forward string
	// Args are passed to the mods' start handlers.
	Args []string
}

// ReadOptions reads a command's Flags.
func ReadOptions(c *cli.Context) (Options, error) {
	args, _ := c.Context.Value(argsKey{}).([]string)
	options := Options{
		Port:         c.Uint("port"),
		NoGame:       c.Bool("no-game"),
		Sandbox:      c.Bool("sandbox"),
		SandboxHost:  c.Bool("sandbox-host"),
		VConsole:     c.Bool("vconsole"),
		VConsolePort: c.Uint("vconsole-port"),
		UIPort:       c.Uint("ui-port"),
		UIRelay:      c.String("ui-relay"),
		Forward:      c.String("forward-services"),
		Args:         args,
	}

	// Refuse a console with no launched game to open it.
	switch {
	case options.VConsolePort > 65535:
		return options, errors.New("--vconsole-port takes a port up to 65535")
	case !options.VConsole && options.VConsolePort != 0:
		return options, errors.New("--vconsole-port needs --vconsole")
	case options.VConsole && options.NoGame:
		return options, errors.New("--vconsole opens the console of the game modlock launches, so it does not go with --no-game")
	}
	return options, nil
}

// argsKey keys the mods' start arguments in a command's context.
type argsKey struct{}

// WithArgs returns a context that carries args, the words after "--", to
// ReadOptions for the mods' onStart handlers.
func WithArgs(ctx context.Context, args []string) context.Context {
	return context.WithValue(ctx, argsKey{}, args)
}
