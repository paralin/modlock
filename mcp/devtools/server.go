package devtools

import (
	"context"
	"sync"

	modcli "github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/mcp"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/pkg/errors"
)

// Server is a running dev server or sandbox.
type Server interface {
	// Reload replaces the running mod with the build at path. The result
	// arrives as an event.
	Reload(ctx context.Context, path string) error
	// Call calls a service a running mod serves. The answer arrives as a
	// called event.
	Call(ctx context.Context, call *control.ModCall) error
	// Input passes a player's input to the mods, and returns why none took
	// it, or empty.
	Input(ctx context.Context, input *modcli.Input) string
	// Wait waits for the server to end.
	Wait() error
	// Stop ends the server.
	Stop()
}

// Started is a dev server that is starting up.
type Started struct {
	Server
	// Address is where a client joins, or empty in the sandbox.
	Address string
	// Sandbox says why the mod runs in the sandbox, or is empty when it does
	// not.
	Sandbox string
}

// devServer is the tools' dev server.
type devServer struct {
	// turn lets one call at a time build, start, stop, reload or act on the
	// mod.
	turn

	// mu guards run.
	mu sync.Mutex
	// run is the current server, the last one once it ended, or nil before
	// the first.
	run *run
}

// current returns the running server.
func (d *devServer) current() (*run, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	switch {
	case d.run == nil:
		return nil, errors.New("no dev server is running; start one with dev_start")
	case !d.run.ended():
		return d.run, nil
	case d.run.err != nil:
		return nil, errors.Wrap(d.run.err, "the dev server stopped; start it again with dev_start")
	}
	return nil, errors.New("the dev server has stopped; start it again with dev_start")
}

// newest returns the server started last, which may have ended, or nil before
// the first.
func (d *devServer) newest() *run {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.run
}

// keep makes r the server that runs.
func (d *devServer) keep(r *run) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.run = r
}

// act takes the server's turn and returns the running server, with the
// function that ends the turn.
func (d *devServer) act(ctx context.Context) (*run, func(), error) {
	// Wait for the turn.
	end, err := d.take(ctx)
	if err != nil {
		return nil, nil, err
	}

	// Give it back when there is nothing to act on.
	r, err := d.current()
	if err != nil {
		end()
		return nil, nil, err
	}
	return r, end, nil
}

// address returns where a client joins the running server.
func (d *devServer) address() (string, error) {
	r, err := d.current()
	if err != nil {
		return "", err
	}
	if r.started.Address == "" {
		return "", errors.New("the sandbox has no server to join; it needs the game")
	}
	return r.started.Address, nil
}

// stop ends the running server, if any, and reports whether there was one.
// Callers hold the turn, or are the last to use the server.
func (d *devServer) stop(ctx context.Context) bool {
	running, err := d.current()
	if err != nil {
		return false
	}
	running.stop(ctx)
	return true
}

// close stops the server once the call in progress ended, or took too long to.
func (d *devServer) close() {
	defer d.last()()
	d.stop(context.Background())
}

// registerServer adds the tools that act on the mod and its server.
func (t *Tools) registerServer(server *mcp.Server) {
	// Build a mod and run it.
	mcp.AddTool(server, mcp.Tool{
		Name: "mod_build", Title: "Build mod",
		Description: "Check and build a mod project without running it. Returns the problems found, each with its file and line.",
	}, t.modBuild)
	mcp.AddTool(server, mcp.Tool{
		Name: "dev_start", Title: "Start dev server",
		Description: "Build a mod project and run it in a local Deadlock server, or in the sandbox (no game, one stand-in player) " +
			"where the game is not installed. Returns once the mod started or failed. Launches no client; use client_launch " +
			"after it.",
	}, t.devStart)
	mcp.AddTool(server, mcp.Tool{
		Name: "dev_stop", Title: "Stop dev server", Destructive: true,
		Description: "Stop the dev server or sandbox. Players on it are disconnected.",
	}, t.devStop)
	mcp.AddTool(server, mcp.Tool{
		Name: "mod_reload", Title: "Rebuild and reload mod",
		Description: "Build the running project again and replace the running mod with the result, keeping the server and its players. " +
			"A failed build leaves the old one running. Returns once the new build started or failed.",
	}, t.modReload)

	// Read what it does, and act in it.
	mcp.AddTool(server, mcp.Tool{
		Name: "mod_log", Title: "Read mod log", ReadOnly: true,
		Description: "Read what happened in the dev server, newest last: the mod's log lines, starts, failures, messages shown to " +
			"players, chat, joins and slow frames. Each line begins with its sequence. Pass the last one as after to read " +
			"only what is newer, and wait_seconds to wait for it.",
	}, t.modLog)
	mcp.AddTool(server, mcp.Tool{
		Name: "mod_eval", Title: "Run code in mod",
		Description: "Run one line of code in the running mod at its language's console and return what it prints. Only mods written " +
			"in Python have a console. For example: modlock.players()",
	}, t.modEval)
	mcp.AddTool(server, mcp.Tool{
		Name: "sandbox_input", Title: "Act as the player",
		Description: "Act as a player in the running mod: send a chat command, press a button in the mod's interface, or change one of " +
			"its inputs. Give exactly one. In the sandbox the stand-in player acts; in a game server the first connected " +
			"player does, and only commands and presses reach it. Read the ids of buttons and inputs with status and its " +
			"interface argument, and what the mod did with mod_log.",
	}, t.sandboxInput)
	mcp.AddTool(server, mcp.Tool{
		Name: "status", Title: "Status", ReadOnly: true,
		Description: "Report the dev server, its mods and players, and the connection to the game's client. With interface, also what " +
			"the mods show on a player's screen.",
	}, t.status)
}

// noArgs are the arguments of a tool that takes none.
type noArgs struct{}

// devStop stops the server.
func (t *Tools) devStop(ctx context.Context, _ noArgs) (*mcp.Result, error) {
	// Stop it, if one runs.
	end, err := t.server.take(ctx)
	if err != nil {
		return nil, err
	}
	defer end()
	if !t.server.stop(ctx) {
		return mcp.Text("no dev server was running"), nil
	}

	// A call cut short does not know whether the server ended.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return mcp.Text("the dev server stopped"), nil
}

// statusArgs are status's arguments.
type statusArgs struct {
	// Interface includes what the mods show on a player's screen.
	Interface bool `json:"interface,omitempty" doc:"Include the nodes of the mods' interfaces on the first player's screen, without their styles."`
}

// status describes the server and the client. It takes no turn, so it answers
// while they work.
func (t *Tools) status(_ context.Context, args statusArgs) (*mcp.Result, error) {
	// Describe the client, and say that no server has run yet.
	described := map[string]any{
		"server":       map[string]any{"state": "none"},
		"client":       t.client.describe(),
		"log_sequence": t.journal.sequence(),
	}

	// Describe the server, or the last one, with its screen when asked to.
	if r := t.server.newest(); r != nil {
		described["server"] = r.describe()
		if args.Interface {
			shown, err := r.shown()
			if err != nil {
				return nil, err
			}
			described["interface"] = shown
		}
	}
	return mcp.JSON(described)
}
