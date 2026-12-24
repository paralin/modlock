package devtools

import (
	"cmp"
	"context"
	"time"

	"github.com/paralin/modlock/mcp"
	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/pkg/errors"
)

// startWait is how long dev_start waits for the mod by default, which a game
// server's first map load can take most of.
const startWait = 90 * time.Second

// Start describes a dev server to start.
type Start struct {
	// Build is the built mod to run.
	Build string
	// Log is the file that takes the game server's console output.
	Log string
	// Port is the game server's UDP port.
	Port uint
	// Sandbox runs the mod without the game.
	Sandbox bool
	// Args are passed to the mod's start handlers.
	Args []string
	// Events receives the server's events.
	Events func(*control.HostEvent)
}

// startArgs are dev_start's arguments.
type startArgs struct {
	// Project is the project's directory, or empty for the one the tools were
	// started for.
	Project string `json:"project,omitempty" doc:"The project's directory. Default: the directory this server was started for."`
	// Sandbox runs the mod without the game even where it is installed.
	Sandbox bool `json:"sandbox,omitempty" doc:"Use the sandbox even where the game is installed. It starts in a moment, and most of what needs the game's world does nothing in it."`
	// Release builds as publishing does.
	Release bool `json:"release,omitempty" doc:"Build as modlock publish does, which is slower."`
	// Args are passed to the mod's start handlers.
	Args []string `json:"args,omitempty" doc:"Words for the mod's onStart handlers."`
	// Port is the game server's UDP port, or zero for the configured one.
	Port uint `json:"port,omitempty" max:"65535" doc:"The game server's UDP port."`
	// WaitSeconds bounds the wait for the mod, or is nil for startWait.
	WaitSeconds *float64 `json:"wait_seconds,omitempty" min:"0" max:"600" doc:"How long to wait for the mod to start. The server keeps starting after it. Default: 90."`
}

// devStart builds a project and starts a server with it.
func (t *Tools) devStart(ctx context.Context, args startArgs) (*mcp.Result, error) {
	// Run one server at a time.
	end, err := t.server.take(ctx)
	if err != nil {
		return nil, err
	}
	defer end()
	if _, err := t.server.current(); err == nil {
		return nil, errors.New("a dev server is already running; use mod_reload to load your changes, or dev_stop first")
	}

	// Build the mod and start the server.
	opened, err := t.openProject(args.Project)
	if err != nil {
		return nil, err
	}
	if err := build(ctx, opened, args.Release); err != nil {
		return nil, err
	}
	r, err := t.start(ctx, opened, args)
	if err != nil {
		return nil, err
	}

	// Wait for the mod.
	wait := startWait
	if args.WaitSeconds != nil {
		wait = seconds(*args.WaitSeconds)
	}
	limited, done := context.WithTimeout(ctx, wait)
	defer done()
	r.settle(limited)
	if r.ended() {
		return nil, errors.Errorf("the server stopped before the mod started: %v; its console output is in %s", r.err, r.log)
	}

	// Describe the server, which runs on even when the mod failed.
	result, err := mcp.JSON(r.describe())
	if err != nil {
		return nil, err
	}
	result.IsError = r.failed()
	return result, nil
}

// start starts a server with the built project and keeps it as the one that
// runs. The server outlives ctx once it has started.
func (t *Tools) start(ctx context.Context, opened *project.Project, args startArgs) (*run, error) {
	// End a start that ctx cuts short.
	r := newRun(opened)
	running, cancel := context.WithCancel(t.ctx)
	abandon := context.AfterFunc(ctx, cancel)

	// Start the server.
	started, err := t.config.Start(running, Start{
		Build:   opened.Output(),
		Log:     r.log,
		Port:    cmp.Or(args.Port, t.config.Port),
		Sandbox: args.Sandbox,
		Args:    args.Args,
		Events: func(event *control.HostEvent) {
			t.journal.record(event)
			r.follow(event)
		},
	})
	if err != nil {
		cancel()
		return nil, err
	}

	// Keep it until it ends by itself or the tools close.
	abandon()
	r.watch(started, cancel)
	t.server.keep(r)
	return r, nil
}
