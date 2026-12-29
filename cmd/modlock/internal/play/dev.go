package play

import (
	"context"
	"net"
	"path/filepath"
	"slices"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/build"
	"github.com/paralin/modlock/cmd/modlock/internal/loopback"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/cmd/modlock/internal/preview"
	"github.com/paralin/modlock/cmd/modlock/internal/server"
	"github.com/paralin/modlock/js"
)

// Offer offers a person the editor extension, once ever, before a session's
// output starts. An error ends the command.
type Offer func(ctx context.Context, out *output.Printer) error

// DevCommand runs a mod in a local server and reloads it on each save, unless
// --watch=false. It serves the preview page, which draws the mod's interface.
func DevCommand(out *output.Printer, offer Offer) *cli.Command {
	return &cli.Command{
		Name:      "dev",
		Usage:     "build the mod and run it in a local server, or in the sandbox without the game",
		ArgsUsage: "[DIRECTORY] [-- ARG...]",
		Flags: append(
			slices.Clone(server.Flags),
			&cli.BoolFlag{
				Name:  "watch",
				Value: true,
				Usage: "rebuild the mod and reload it on each save; --watch=false builds it once",
			},
			build.ReleaseFlag,
			&cli.UintFlag{
				Name:  "preview-port",
				Value: previewPort,
				Usage: "the loopback port of the page that draws the mod's interface; 0 turns it off",
			},
		),
		Action: func(c *cli.Context) error {
			return develop(c, out, "dev", offer)
		},
	}
}

// develop runs command, which builds the mod and runs it in a local server,
// rebuilding and reloading it on each save when watching. Hosting is optional.
func develop(c *cli.Context, out *output.Printer, command string, offer Offer) error {
	// Open the project.
	options, err := server.ReadOptions(c)
	if err != nil {
		return err
	}
	opened, err := build.Open(c)
	if err != nil {
		return err
	}
	out.Header(command, opened.Manifest.GetSlug())
	if err := offer(c.Context, out); err != nil {
		return err
	}

	// Serve the preview page, which takes the player's input once the mods
	// run: in the sandbox as the stand-in player, or in a game session as
	// the first connected human.
	mods := []string{opened.Output()}
	dev := newDevelopment(out, opened, c.Bool("watch"), func(ctx context.Context) error {
		return build.Project(ctx, out, opened, build.Mode(c))
	}, func(ctx context.Context) (server.Server, error) {
		return server.Start(ctx, out, options, mods, filepath.Join(opened.Output(), "server.log"))
	})
	out.Tap(dev.observe)
	if port := c.Uint("preview-port"); port != 0 {
		servePreview(c.Context, out, int(port), opened.Output(), dev.watch, dev.input)
	}

	// Build, then run the session once it starts.
	players := gather(c, out)
	go dev.run(c.Context)
	running, err := dev.wait(c.Context)
	if err != nil || running == nil {
		return err
	}
	return run(c, out, running, players, mods)
}

// servePreview serves the preview page on the loopback port until ctx ends,
// for the mod built in built that rebuilds on each save when watch is true,
// passing its input to input. Another program on the port moves the page to a
// free one. The page is optional: when it cannot start, the mod runs without
// it.
func servePreview(ctx context.Context, out *output.Printer, port int, built string, watch bool, input preview.Input) {
	// Find the page's files in the library, and listen.
	library, err := js.Library(ctx)
	var listener net.Listener
	if err == nil {
		listener, err = loopback.Listen(port)
	}
	if err != nil {
		out.Mark(output.Warning, "the preview page is off: "+err.Error())
		return
	}

	// Serve the page, which follows the command line's events.
	page := preview.New(filepath.Join(library, js.Preview), built, watch, input)
	out.Tap(page.Observe)
	go func() { _ = loopback.Serve(ctx, listener, page) }()
	out.Field("preview", "http://"+listener.Addr().String()+"/")
}
