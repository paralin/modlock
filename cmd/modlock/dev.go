package main

import (
	"context"
	"crypto/sha256"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/aperturerobotics/cli"
	modcli "github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/build"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/internal/preview"
	"github.com/paralin/modlock/js"
	"github.com/paralin/modlock/sandbox"
	"github.com/paralin/modlock/session"
	"github.com/pkg/errors"
)

// previewPort is the default loopback port of the preview page. Hyperline's
// desktop holds 4321 while it runs, so a creator can run both.
const previewPort = 4322

// devCommand runs a mod in a local server and reloads it on each save,
// unless --watch=false. It serves the preview page, which draws the mod's interface.
func devCommand(out *output.Printer) *cli.Command {
	return &cli.Command{
		Name:      "dev",
		Usage:     "build the mod and run it in a local server, or in the sandbox without the game",
		ArgsUsage: "[DIRECTORY] [-- ARG...]",
		Flags: append(
			slices.Clone(sessionFlags),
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
			return runDev(c, out, "dev")
		},
	}
}

// runDev runs command, which builds the mod and runs it in a local server,
// rebuilding and reloading it on each save when watching. Hosting is optional.
func runDev(c *cli.Context, out *output.Printer, command string) error {
	// Open the project.
	options, err := readSessionOptions(c)
	if err != nil {
		return err
	}
	opened, err := build.Open(c)
	if err != nil {
		return err
	}
	out.Header(command, opened.Manifest.GetSlug())

	// Offer the Modlock extension, once, to the editor whose terminal this
	// is, before the build's output starts.
	if err := offerExtensionOnce(c.Context, out); err != nil {
		return cancelled(err)
	}

	// Serve the preview page, which takes the player's input once the mods
	// run: in the sandbox as the stand-in player, or in a game session as
	// the first connected human.
	watch := c.Bool("watch")
	var box atomic.Pointer[sandbox.Sandbox]
	var game atomic.Pointer[session.Session]
	if port := c.Uint("preview-port"); port != 0 {
		servePreview(c.Context, out, int(port), opened.Output(), watch, func(ctx context.Context, in *modcli.Input) string {
			if box := box.Load(); box != nil {
				return deliver(ctx, box, in)
			}
			if game := game.Load(); game != nil {
				return deliverGame(ctx, game, in)
			}
			return "the preview passes input to the mods once they run"
		})
	}

	// Keep every player's interface from the first event, for guests.
	feed := observeHosting(c, out)
	feedControllers := observeControllers(c, out, feed)

	// Build now and, when watching, after each save. The first good
	// build starts the server and each later one reloads the mod; a
	// failed build keeps the running one, and with --watch=false ends the
	// command. A build that made the same mod as the running one, after a
	// save outside its inputs such as a note, leaves the game alone. Watch
	// calls rebuild on one goroutine.
	var running server
	var loaded [sha256.Size]byte
	started := make(chan error, 1)
	rebuild := func() {
		// Keep the running mod when the build fails.
		if err := build.Project(c.Context, out, opened, build.Mode(c)); err != nil {
			if !watch {
				started <- errors.Wrap(err, "the build failed; fix it and run again")
				return
			}
			out.Mark(output.Failure, "the build failed; fix it and save to try again")
			return
		}
		built, err := opened.Fingerprint()
		if err != nil {
			out.Mark(output.Warning, err.Error())
		}

		// Reload a running server when the mod changed, or start the first one.
		if running != nil {
			if err == nil && built == loaded {
				out.Mark(output.Detail, "the mod did not change; the game keeps running it")
				return
			}
			loaded = built
			_ = running.Reload(c.Context, opened.Output())
			return
		}
		loaded = built
		running, err = startSession(c.Context, out, options, []string{opened.Output()}, filepath.Join(opened.Output(), "server.log"))
		if sandboxed, ok := running.(*sandbox.Sandbox); ok {
			box.Store(sandboxed)
		}
		if play, ok := running.(*session.Session); ok {
			game.Store(play)
		}
		started <- err
	}

	// Build once, then after each save when watching.
	go func() {
		rebuild()
		if !watch {
			return
		}
		err := opened.Watch(c.Context, func() {
			out.Mark(output.Working, "rebuilding "+opened.Manifest.GetSlug())
			rebuild()
		})
		if err != nil && c.Context.Err() == nil {
			out.Mark(output.Warning, errors.Wrap(err, "stopped watching").Error())
		}
	}()

	// Run the session once it starts.
	select {
	case <-c.Context.Done():
		return nil
	case err := <-started:
		if err != nil {
			return err
		}
	}
	defer running.Stop()
	feedControllers(running)
	if feed != nil {
		go hostSession(c, out, running, feed, []string{opened.Output()})
	}
	return waitSession(c, out, running)
}

// servePreview serves the preview page on the loopback port until ctx ends,
// for the mod built in built that rebuilds on each save when watch is true,
// passing its input to input. Another program on the port moves the page to a
// free one. The page is optional: when it cannot start, the mod runs without
// it.
func servePreview(ctx context.Context, out *output.Printer, port int, built string, watch bool, input preview.Input) {
	// Find the page's files in the library.
	library, err := js.Library(ctx)
	if err != nil {
		out.Mark(output.Warning, "the preview page is off: "+err.Error())
		return
	}
	page := preview.New(filepath.Join(library, js.Preview), built, watch, input)

	// Listen on loopback, on a free port when another program holds this one,
	// and follow the command line's events.
	listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		listener, err = net.Listen("tcp", "127.0.0.1:0")
	}
	if err != nil {
		out.Mark(output.Warning, "the preview page is off: "+err.Error())
		return
	}
	out.Tap(page.Observe)
	server := &http.Server{Handler: page, ReadHeaderTimeout: 10 * time.Second}
	context.AfterFunc(ctx, func() { _ = server.Close() })
	go func() { _ = server.Serve(listener) }()
	out.Field("preview", "http://"+listener.Addr().String()+"/")
}
