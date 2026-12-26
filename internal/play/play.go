// Package play runs mods in a local Deadlock server or in the sandbox, lets
// friends join the server, and joins one that another PC hosts.
package play

import (
	"context"
	"crypto/sha256"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/internal/build"
	"github.com/paralin/modlock/internal/daemon"
	"github.com/paralin/modlock/internal/preview"
	"github.com/paralin/modlock/internal/report"
	"github.com/paralin/modlock/js"
	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/pkg/errors"
)

// Options describes a run of mods.
type Options struct {
	// Version is the release whose host runs the mods.
	Version string
	// Project is the mod project to build and run, or nil to run Mods.
	Project *project.Project
	// Mode is the build Project gets.
	Mode project.Mode
	// Watch rebuilds Project after each save and reloads the mod.
	Watch bool
	// Preview is the loopback port of the page that draws Project's
	// interface, or zero for none.
	Preview int
	// Mods are the built mods to run without a project.
	Mods []string
	// Args are passed to the mods' start handlers.
	Args []string

	// Port is the server's UDP port.
	Port uint16
	// NoGame leaves the player's game for them to start.
	NoGame bool
	// Sandbox runs the mods without the game, even where the game runs.
	Sandbox bool
	// SandboxHost runs the mods in modlock-host with no game instead of the Go
	// sandbox.
	SandboxHost bool
	// VConsole launches the client with its developer console open.
	VConsole bool
	// VConsolePort is the TCP port for VConsole, or zero for a free one.
	VConsolePort int
	// Interface says how the game reads the mods' interfaces.
	Interface Interface
	// Forward is the origin that answers the services the mods name, or empty
	// for the projects' fixtures.
	Forward string
	// ByCode lets friends join by a code.
	ByCode bool
	// Lobby lets friends join through a Hyperline lobby.
	Lobby bool

	// SessionFile is the saved sign-in that forwarded calls use.
	SessionFile string
	// Connect connects to this PC's daemon, which hosts the session.
	Connect func(ctx context.Context) (*daemon.Client, error)
	// Input is read for the player's input, one line at a time.
	Input io.Reader
	// Program is whether a program writes Input: each line is a cli.Input as
	// JSON, and the run ends when Input does.
	Program bool
	// Output receives the build tools' own output.
	Output io.Writer
	// LogFile overrides the server console log path when non-empty.
	LogFile string
}

// run is one Run. Its loop alone starts, reloads and stops the game.
type run struct {
	Options
	// send receives every report.
	send report.Func
	// page is the preview page, or nil.
	page *preview.Page
	// share follows the players for guests and controllers.
	share *sharing
	// frames names the source of slow frames, by the running mods.
	frames *locator

	// started is the slug of the mod that started or reloaded last, which
	// takes console lines.
	started atomic.Pointer[string]
	// modFailed is set when the running mod fails so the next save reloads it
	// even if its build fingerprint did not change.
	modFailed atomic.Bool
	// playing is the running game, for the input that arrives beside the loop.
	playing atomic.Pointer[game]
	// ended receives why the game ended, once.
	ended chan error
	// closed is closed when a program closes the input.
	closed chan struct{}
	// background holds the goroutines that end with the run's context.
	background sync.WaitGroup
	// buildFn and startFn override build and startGame in tests when non-nil.
	buildFn func(context.Context) built
	startFn func(context.Context, []string) (game, error)
}

// Run runs the mods until the game ends, ctx ends or a program closes the
// input, and sends its progress to send. Only the game ending with an error, or
// failing to start, is an error. When it returns, the game is stopped.
func Run(ctx context.Context, options Options, send report.Func) error {
	// Follow the events that guests, controllers and the preview need from the
	// first one on.
	ctx, cancel := context.WithCancel(ctx)
	r := &run{Options: options, send: send, ended: make(chan error, 1), closed: make(chan struct{})}
	r.share = newSharing(ctx, &r.Options, send)
	defer r.background.Wait()
	defer cancel()
	if options.Project != nil && options.Preview != 0 {
		r.servePreview(ctx)
	}

	// Run the loop. An end the person asked for is not an error.
	err := r.loop(ctx)
	if ctx.Err() != nil {
		return nil
	}
	return err
}

// built is the result of a build of the project.
type built struct {
	// sum is the fingerprint of the built mod.
	sum [sha256.Size]byte
	// err is why the build failed.
	err error
	// unknown is why the fingerprint could not be read, or nil.
	unknown error
}

// loop builds, starts and reloads the mods, and stops the game before it
// returns. The first good build starts the game and each later one reloads the
// mod. A failed build keeps the running one, and ends a run that does not watch.
func (r *run) loop(ctx context.Context) error {
	// Start built mods at once, or build the project.
	defer r.stop()
	builds := make(chan built, 1)
	saves := make(chan struct{}, 1)
	if r.Project == nil {
		if err := r.start(ctx, r.Mods); err != nil {
			return err
		}
	} else {
		go func() { builds <- r.build(ctx) }()
	}

	// Build one save at a time; one that arrives meanwhile builds next.
	var loaded [sha256.Size]byte
	building, waiting, watching := true, false, false
	rebuild := func() {
		building, waiting = true, false
		r.send(report.Note(report.Wait, "rebuilding "+r.Project.Manifest.GetSlug()))
		go func() { builds <- r.build(ctx) }()
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-r.closed:
			return nil
		case err := <-r.ended:
			r.ended <- err
			return errors.Wrap(err, "the server stopped")
		case <-saves:
			if building {
				waiting = true
			} else {
				rebuild()
			}
		case result := <-builds:
			building = false
			if ctx.Err() != nil {
				return nil
			}
			if err := r.apply(ctx, result, &loaded); err != nil {
				return err
			}
			if r.Watch && !watching {
				watching = true
				go r.watch(ctx, saves)
			}
			if waiting {
				rebuild()
			}
		}
	}
}

// build builds the project.
func (r *run) build(ctx context.Context) built {
	if r.buildFn != nil {
		return r.buildFn(ctx)
	}
	var result built
	if result.err = build.Project(ctx, r.Project, r.Mode, r.Output, r.report); result.err == nil {
		result.sum, result.unknown = r.Project.Fingerprint()
	}
	return result
}

// apply starts the game with the first good build, or reloads the running mod
// with result. A build that made the mod loaded describes, after a save outside
// its inputs such as a note, leaves the game alone.
func (r *run) apply(ctx context.Context, result built, loaded *[sha256.Size]byte) error {
	// Keep the running mod when the build failed.
	if result.err != nil {
		if !r.Watch {
			return errors.Wrap(result.err, "the build failed; fix it and run again")
		}
		r.send(report.Note(report.Fail, "the build failed; fix it and save to try again"))
		return nil
	}
	if result.unknown != nil {
		r.send(report.Note(report.Warn, result.unknown.Error()))
	}

	// Leave a mod that did not change unless it failed and is no longer running.
	playing := r.playing.Load()
	if playing != nil && result.unknown == nil && result.sum == *loaded && !r.modFailed.Load() {
		r.send(report.Note(report.Detail, "the mod did not change; the game keeps running it"))
		return nil
	}

	// Load it.
	*loaded = result.sum
	r.modFailed.Store(false)
	if playing == nil {
		return r.start(ctx, []string{r.Project.Output()})
	}
	_ = (*playing).Reload(ctx, r.Project.Output())
	return nil
}

// watch puts a token in saves after each burst of saves, until ctx ends.
func (r *run) watch(ctx context.Context, saves chan<- struct{}) {
	err := r.Project.Watch(ctx, func() {
		select {
		case saves <- struct{}{}:
		default:
		}
	})
	if err != nil && ctx.Err() == nil {
		r.send(report.Note(report.Warn, errors.Wrap(err, "stopped watching").Error()))
	}
}

// start starts the game with mods, then takes the player's input and shares
// the game.
func (r *run) start(ctx context.Context, mods []string) error {
	// Start it.
	startGame := r.startGame
	if r.startFn != nil {
		startGame = r.startFn
	}
	started, err := startGame(ctx, mods)
	if err != nil {
		return err
	}
	r.playing.Store(&started)

	// Follow it. The reader of the input ends with the process, because a read
	// of standard input cannot be stopped.
	go func() { r.ended <- started.Wait() }()
	go r.readInput(ctx)
	r.background.Go(func() { started.Share(ctx, r.share) })
	return nil
}

// stop stops the game, if one started, and waits for its last events.
func (r *run) stop() {
	if playing := r.playing.Load(); playing != nil {
		(*playing).Stop()
		<-r.ended
	}
}

// report passes a report on, first to those who follow the game's events.
func (r *run) report(one report.Report) {
	if event := one.Event(); event != nil {
		if r.page != nil {
			r.page.Observe(event)
		}
		if host := event.GetHost(); host != nil {
			r.share.observe(host)
		}
	}
	r.send(one)
}

// host reports one event of the game.
func (r *run) host(event *control.HostEvent) {
	r.frames.locate(event)
	if started := event.GetStarted(); started != nil {
		mod := started.GetMod()
		r.started.Store(&mod)
	}
	if event.GetFailed() != nil {
		r.modFailed.Store(true)
	}
	r.report(report.Event(&cli.Event{Body: &cli.Event_Host{Host: event}}))
}

// logPath is the file the server's console goes to: beside a project's build,
// or in Modlock's cache for built mods.
func (r *run) logPath() (string, error) {
	// Keep a project's log with its build.
	if r.Project != nil {
		return filepath.Join(r.Project.Output(), "server.log"), nil
	}

	// Keep a built mod's log in the cache.
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cache, "modlock", "server.log"), nil
}

// configPath returns the path of name in Modlock's configuration directory,
// which keeps the players' settings and the mods' files, or empty when this
// computer has no such directory.
func configPath(name string) string {
	config, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(config, "modlock", name)
}

// servePreview serves the page that draws the project's interface on the
// loopback port the options name, or on a free one when another program holds
// it, until ctx ends. The mods run without the page when it cannot start.
func (r *run) servePreview(ctx context.Context) {
	// Find the page's files in the library.
	library, err := js.Library(ctx)
	if err != nil {
		r.send(report.Note(report.Warn, "the preview page is off: "+err.Error()))
		return
	}
	page := preview.New(filepath.Join(library, js.Preview), r.Project.Output(), r.Watch, func(ctx context.Context, in *cli.Input) string {
		if err := r.deliver(ctx, in); err != nil && ctx.Err() == nil {
			return err.Error()
		}
		return ""
	})

	// Serve it.
	listener, err := Listen(r.Preview)
	if err != nil {
		r.send(report.Note(report.Warn, "the preview page is off: "+err.Error()))
		return
	}
	r.page = page
	server := &http.Server{Handler: page, ReadHeaderTimeout: 10 * time.Second}
	context.AfterFunc(ctx, func() { _ = server.Close() })
	go func() { _ = server.Serve(listener) }()
	r.send(report.Field("preview", "http://"+listener.Addr().String()+"/"))
}
