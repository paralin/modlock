package main

import (
	"cmp"
	"context"
	"os"
	"path/filepath"

	"github.com/aperturerobotics/cli"
	modcli "github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/internal/build"
	"github.com/paralin/modlock/internal/play"
	"github.com/paralin/modlock/internal/report"
	"github.com/paralin/modlock/internal/studio"
	"github.com/paralin/modlock/mcp"
	"github.com/paralin/modlock/mcp/devtools"
	"github.com/paralin/modlock/session"
	"github.com/paralin/modlock/source2/vconsole"
	"github.com/pkg/errors"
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
				Stock:   build.StockFiles(),
				Start:   startTools,
				Starter: func() (vconsole.Starter, error) { return session.FindSteam() },
				Game:    citadelDir,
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

// citadelDir returns the installed game's game/citadel directory.
func citadelDir() (string, error) {
	dir, err := build.GameDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "game", "citadel"), nil
}

// startTools starts the dev server a tool asks for, as modlock dev --no-game
// does, and reports its progress on standard error.
func startTools(ctx context.Context, start devtools.Start) (*devtools.Started, error) {
	started := &devtools.Started{}
	out := newPrinter(Version)
	send := func(item report.Report) {
		if ev := item.Event(); ev != nil {
			if host := ev.GetHost(); host != nil {
				start.Events(host)
			}
			if sb := ev.GetSandbox(); sb != nil {
				started.Sandbox = sb.GetReason()
			}
		}
		out.Print(item)
	}
	handle, err := play.Start(ctx, play.Options{
		Version: Version,
		Mods:    []string{start.Build},
		Args:    start.Args,
		Port:    uint16(start.Port),
		NoGame:  true,
		Sandbox: start.Sandbox,
		LogFile: start.Log,
		Interface: play.Interface{
			Port:  session.DefaultInterfacePort,
			Relay: session.DefaultRelay,
		},
	}, send)
	if err != nil {
		return nil, err
	}
	started.Server = toolServer{handle}
	started.Address = handle.Address
	return started, nil
}

// renderTools draws the pictures a tool asks for, as modlock studio render
// does, and reports its progress on standard error.
func renderTools(ctx context.Context, job devtools.Render, most int) ([]devtools.Picture, error) {
	out := newPrinter(Version)
	var planned interface {
		Pictures(open studio.Open, dir string) ([]studio.Picture, error)
	}
	if job.Map == "" {
		planned = &studio.Models{
			Targets:        job.Models,
			Views:          job.Views,
			Turntable:      job.Turntable,
			TurntablePitch: 15,
			Fov:            30,
			Size:           cmp.Or(job.Size, 1024),
			Margin:         0.04,
			Tint:           cmp.Or(job.Tint, "ffffff"),
		}
	} else {
		planned = &studio.Map{
			Name:   job.Map,
			Poses:  job.Poses,
			Width:  cmp.Or(job.Width, 1920),
			Height: cmp.Or(job.Height, 1080),
		}
	}

	var page string
	var assets *studio.Assets
	pictures, err := planned.Pictures(func(over ...string) (*studio.Assets, error) {
		var err error
		if page, assets, err = openStudio(ctx, out, over...); err != nil {
			return nil, err
		}
		return assets, assets.Err()
	}, job.Out)
	if err != nil {
		return nil, err
	}
	if most > 0 && len(pictures) > most {
		return nil, errors.Errorf("that would draw %d pictures, past the limit of %d", len(pictures), most)
	}
	if err := os.MkdirAll(job.Out, 0o755); err != nil {
		return nil, err
	}
	listener, err := play.Listen(0)
	if err != nil {
		return nil, err
	}
	var results []devtools.Picture
	err = studio.ShootEach(ctx, listener, page, assets, pictures, "", out.Print, func(drawn studio.Picture, result *studio.ShotResult) {
		results = append(results, devtools.Picture{
			File: drawn.File, Subject: drawn.Subject, Missing: result.GetMissing(), Error: result.GetError(),
		})
	})
	if err != nil {
		return nil, err
	}
	return results, nil
}

// toolServer adapts play.Handle to devtools.Server.
type toolServer struct{ *play.Handle }

// Input passes in to the mods and returns any refusal text.
func (s toolServer) Input(ctx context.Context, in *modcli.Input) string {
	if err := s.Deliver(ctx, in); err != nil {
		return err.Error()
	}
	return ""
}
