package main

import (
	"cmp"
	"context"
	"os"
	"strconv"

	"github.com/aperturerobotics/cli"
	modcli "github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/game"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/cmd/modlock/internal/render"
	"github.com/paralin/modlock/internal/studio"
	"github.com/paralin/modlock/mcp"
	"github.com/paralin/modlock/mcp/devtools"
	"github.com/paralin/modlock/sandbox"
	"github.com/paralin/modlock/session"
	"github.com/paralin/modlock/source2/vconsole"
)

// mcpCommand serves Modlock's tools to a coding assistant.
func mcpCommand() *cli.Command {
	return &cli.Command{
		Name:      "mcp",
		Usage:     "let a coding assistant build, run and inspect mods over the Model Context Protocol",
		ArgsUsage: "[DIRECTORY]",
		Description: "The assistant starts this command and talks to it on standard input and output.\n" +
			"DIRECTORY is the mod project its tools use, or the current directory. With --http,\n" +
			"the server instead listens on a loopback address, where any program on this\n" +
			"computer can use it. When it ends, it stops its dev server and restores the\n" +
			"console variables it changed in the game.",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "http", Usage: "serve HTTP on this loopback `ADDRESS`, such as 127.0.0.1:7778, instead of standard input and output"},
			&cli.UintFlag{Name: "port", Value: session.DefaultPort, Usage: "the dev server's UDP port"},
		},
		Action: func(c *cli.Context) error {
			// Keep standard output for the messages, since a build or a mod's
			// progress prints there too.
			stdout := os.Stdout
			os.Stdout = os.Stderr
			defer func() { os.Stdout = stdout }()

			// Make the tools.
			tools := devtools.New(devtools.Config{
				Project: c.Args().First(),
				Port:    c.Uint("port"),
				Stock:   game.Stock(),
				Start:   startTools,
				Starter: func() (vconsole.Starter, error) { return session.FindSteam() },
				Game:    game.Archives,
				Render:  renderTools,
			})
			defer tools.Close()
			server := mcp.NewServer("modlock", Version, devtools.Instructions)
			tools.Register(server)

			// Serve until the client leaves or a signal ends the command.
			address := c.String("http")
			if address == "" {
				return server.ServeStdio(c.Context, os.Stdin, stdout)
			}
			listener, err := mcp.ListenLoopback(address)
			if err != nil {
				return err
			}
			_, _ = os.Stderr.WriteString("serving MCP at http://" + listener.Addr().String() + mcp.Endpoint + "\n")
			return server.ServeHTTP(c.Context, listener)
		},
	}
}

// startTools starts the dev server a tool asks for, as modlock dev --no-game
// does, and reports its progress on standard error.
func startTools(ctx context.Context, start devtools.Start) (*devtools.Started, error) {
	// Pass on the events, and learn why the mod runs in the sandbox.
	started := &devtools.Started{}
	out := &output.Printer{Version: Version}
	out.Tap(func(event *modcli.Event) {
		if host := event.GetHost(); host != nil {
			start.Events(host)
		}
		if event.GetSandbox() != nil {
			started.Sandbox = event.GetSandbox().GetReason()
		}
	})

	// Start the server, which launches no game.
	running, err := startSession(ctx, out, sessionOptions{
		port:    start.Port,
		noGame:  true,
		sandbox: start.Sandbox,
		uiPort:  session.DefaultInterfacePort,
		uiRelay: session.DefaultRelay,
		args:    start.Args,
	}, []string{start.Build}, start.Log)
	if err != nil {
		return nil, err
	}
	started.Server = toolServer{running}
	if _, sandboxed := running.(*sandbox.Sandbox); !sandboxed {
		started.Address = "127.0.0.1:" + strconv.Itoa(int(start.Port))
	}
	return started, nil
}

// renderTools draws the pictures a tool asks for, as modlock studio render
// does, and reports its progress on standard error.
func renderTools(ctx context.Context, job devtools.Render, most int) ([]devtools.Picture, error) {
	// Take the command's defaults for what the job leaves out.
	options := render.Defaults()
	options.Models, options.Views, options.Turntable = job.Models, job.Views, job.Turntable
	options.Map, options.Poses = job.Map, job.Poses
	options.Size = cmp.Or(job.Size, options.Size)
	options.Tint = cmp.Or(job.Tint, options.Tint)
	options.Width = cmp.Or(job.Width, options.Width)
	options.Height = cmp.Or(job.Height, options.Height)
	options.Dir, options.Most = job.Out, most

	// Draw them.
	var pictures []devtools.Picture
	_, err := render.Run(ctx, &output.Printer{Version: Version}, options, func(drawn render.Picture, result *studio.ShotResult) {
		pictures = append(pictures, devtools.Picture{
			File: drawn.File, Subject: drawn.Subject, Missing: result.GetMissing(), Error: result.GetError(),
		})
	})
	if err != nil {
		return nil, err
	}
	return pictures, nil
}

// toolServer is a session that takes a player's input from the tools.
type toolServer struct{ server }

// Input passes in to the mods as the sandbox's stand-in player, or as the
// first player in a game session.
func (s toolServer) Input(ctx context.Context, in *modcli.Input) string {
	switch running := s.server.(type) {
	case *sandbox.Sandbox:
		return deliver(ctx, running, in)
	case *session.Session:
		return deliverGame(ctx, running, in)
	default:
		return "the session takes no input"
	}
}
