package play

import (
	"context"
	"crypto/sha256"
	"sync"

	modcli "github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/cmd/modlock/internal/server"
	"github.com/paralin/modlock/project"
	"github.com/pkg/errors"
)

// buildFunc builds a project.
type buildFunc func(ctx context.Context) error

// startFunc starts a server with the project's build.
type startFunc func(ctx context.Context) (server.Server, error)

// development builds a project, starts it in a server at the first good build,
// and reloads it there at each later one. A failed build keeps the running mod,
// and without watching ends the command. One goroutine, in run, does all of
// it, so only that one starts the server.
type development struct {
	out     *output.Printer
	project *project.Project
	// watch rebuilds on each save.
	watch bool
	// build builds the project, and start starts a server with the build.
	build buildFunc
	start startFunc
	// failed receives why no server will start.
	failed chan error
	// started is closed once running is set.
	started chan struct{}

	// mu guards the fields below.
	mu sync.Mutex
	// loaded is the fingerprint of the build the server runs, or zero when none
	// does, as after the mod failed.
	loaded [sha256.Size]byte
	// ended keeps a build that finishes late from starting a server.
	ended bool
	// starting is closed when the start under way ends, or nil before one.
	starting chan struct{}
	// running is the server, or nil until it started.
	running server.Server
}

// newDevelopment returns the development of opened, which build builds and
// start starts a server with.
func newDevelopment(out *output.Printer, opened *project.Project, watch bool, build buildFunc, start startFunc) *development {
	return &development{
		out:     out,
		project: opened,
		watch:   watch,
		build:   build,
		start:   start,
		failed:  make(chan error, 1),
		started: make(chan struct{}),
	}
}

// run builds now and, when watching, after each save, until ctx ends.
func (d *development) run(ctx context.Context) {
	d.rebuild(ctx)
	if !d.watch {
		return
	}
	err := d.project.Watch(ctx, func() {
		d.out.Mark(output.Working, "rebuilding "+d.project.Manifest.GetSlug())
		d.rebuild(ctx)
	})
	if err != nil && ctx.Err() == nil {
		d.out.Mark(output.Warning, errors.Wrap(err, "stopped watching").Error())
	}
}

// rebuild builds the project, then starts the server or reloads the mod in it.
func (d *development) rebuild(ctx context.Context) {
	// Keep the running mod when the build fails.
	if err := d.build(ctx); err != nil {
		if !d.watch {
			d.failed <- errors.Wrap(err, "the build failed; fix it and run again")
			return
		}
		d.out.Mark(output.Failure, "the build failed; fix it and save to try again")
		return
	}
	built, err := d.project.Fingerprint()
	if err != nil {
		d.out.Mark(output.Warning, err.Error())
	}

	// Note the build before the server runs it, since its failure clears it.
	d.mu.Lock()
	running, loaded := d.running, d.loaded
	d.loaded = built
	d.mu.Unlock()

	// Start the first server.
	if running == nil {
		d.launch(ctx)
		return
	}

	// Reload the mod when it changed or no longer runs. A build that made the
	// same mod, after a save outside its inputs such as a note, leaves the game
	// alone.
	if err == nil && built == loaded {
		d.out.Mark(output.Detail, "the mod did not change; the game keeps running it")
		return
	}
	_ = running.Reload(ctx, d.project.Output())
}

// observe follows the command's events. A mod that failed no longer runs, so
// the next build starts it again even when it made the same mod.
func (d *development) observe(event *modcli.Event) {
	if event.GetHost().GetFailed() == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.loaded = [sha256.Size]byte{}
}

// launch starts the server, unless the command ended during the build.
func (d *development) launch(ctx context.Context) {
	// Say that a start is under way, for the end to wait for.
	d.mu.Lock()
	if d.ended {
		d.mu.Unlock()
		return
	}
	starting := make(chan struct{})
	d.starting = starting
	d.mu.Unlock()
	defer close(starting)

	// Start it.
	running, err := d.start(ctx)
	if err != nil {
		d.failed <- err
		return
	}
	d.mu.Lock()
	d.running = running
	d.mu.Unlock()
	close(d.started)
}

// server returns the running server, or nil until it started.
func (d *development) server() server.Server {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.running
}

// input passes the player's input to the mods, and returns a line for the
// creator when none took it, or empty.
func (d *development) input(ctx context.Context, in *modcli.Input) string {
	if running := d.server(); running != nil {
		return running.Input(ctx, in)
	}
	return "the preview passes input to the mods once they run"
}

// wait returns the server once it started, or why none will. It returns nil
// once ctx ends first.
func (d *development) wait(ctx context.Context) (server.Server, error) {
	select {
	case <-d.started:
		return d.server(), nil
	case err := <-d.failed:
		return nil, err
	case <-ctx.Done():
		d.end()
		return nil, nil
	}
}

// end keeps a build under way from starting a server, and takes down one that
// is starting or started, so the mods never stay mounted in the player's game
// after an interrupted start.
func (d *development) end() {
	// Let a start under way finish.
	d.mu.Lock()
	d.ended = true
	starting := d.starting
	d.mu.Unlock()
	if starting == nil {
		return
	}
	<-starting

	// Take its server down.
	if running := d.server(); running != nil {
		running.Stop()
		_ = running.Wait()
	}
}
