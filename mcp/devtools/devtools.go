// Package devtools are the MCP tools a mod author's assistant works with: they
// build a mod, run it in a local server or the sandbox, talk to it, drive the
// game's client over its own console, and read the game's files.
package devtools

import (
	"context"
	"sync"
	"time"

	modcli "github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/mcp"
	"github.com/paralin/modlock/source2/vconsole"
	"github.com/paralin/modlock/src/host_app/control"
)

// Instructions tell a client's model how the tools go together.
const Instructions = `These tools build, run and inspect a Deadlock mod.

Start with dev_start, which builds the project and runs it in a local server, or in the sandbox (no game, one stand-in player) where the game is not installed. After editing sources, call mod_reload. Nothing watches the files. Read what the mod logged with mod_log, and pass the sequence it ends with as after to read only newer lines.

client_launch starts the Deadlock client with its developer console open and joins the dev server; start the server first, because the game loads the mod's content only as it starts. That client runs with -insecure and cannot join matchmaking until a person restarts it without the tools. client_console, client_cvars, client_camera and client_screenshot then act on it. Console variables changed through the tools are set back by client_restore_cvars, by client_quit, and when this server ends.

vpk_list, kv3_read, panorama_decompile and studio_render read the installed game's files and need nothing running. Use them to find the names of heroes, items, sounds, models and interface files a mod refers to.`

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

// Started is a dev server that is starting up.
type Started struct {
	Server
	// Address is where a client joins, or empty in the sandbox.
	Address string
	// Sandbox says why the mod runs in the sandbox, or is empty when it does
	// not.
	Sandbox string
}

// Config supplies what the tools reach outside this package.
type Config struct {
	// Project is the directory of the project the tools use when a call names
	// none. A relative path in any call starts at the working directory.
	Project string
	// Port is the dev server's UDP port when a call names none.
	Port uint
	// Stock reads a file from the installed game for a build, or is nil.
	Stock func(name string) ([]byte, error)
	// Start starts a dev server, which runs until its Stop or the end of ctx.
	Start func(ctx context.Context, start Start) (*Started, error)
	// Starter finds what launches the game's client.
	Starter func() (vconsole.Starter, error)
	// Game finds the installed game's directory of archives, which holds
	// pak01_dir.vpk.
	Game func() (string, error)
	// Render draws a job's pictures into its directory and describes each. It
	// refuses a job of more than most, unless that is zero.
	Render func(ctx context.Context, job Render, most int) ([]Picture, error)
}

// Tools are the tools and what they run: at most one dev server and one
// connection to a client.
type Tools struct {
	config Config
	// ctx ends when the tools close, and the dev server with it.
	ctx    context.Context
	cancel context.CancelFunc
	// journal keeps the dev servers' events.
	journal journal
	// server is the dev server and client the game's client. Each has its own
	// turn, so a slow screenshot does not hold up a build.
	server devServer
	client gameClient
	// render is the turn of the tool that draws the game's files.
	render turn
	// archives keeps the archive read last.
	archives archives
}

// New returns the tools. Close ends what they start.
func New(config Config) *Tools {
	ctx, cancel := context.WithCancel(context.Background())
	return &Tools{
		config: config,
		ctx:    ctx,
		cancel: cancel,
		server: devServer{turn: make(turn, 1)},
		client: gameClient{turn: make(turn, 1)},
		render: make(turn, 1),
	}
}

// Register adds the tools to server.
func (t *Tools) Register(server *mcp.Server) {
	t.registerServer(server)
	t.registerClient(server)
	t.registerAssets(server)
}

// closeWait is how long Close waits for a call still in progress.
const closeWait = 5 * time.Second

// Close gives the client back its settings and disconnects from it, leaving it
// running, and stops the dev server. End the calls in progress first.
func (t *Tools) Close() {
	var closing sync.WaitGroup
	closing.Go(func() {
		defer t.client.turn.last()()
		t.client.detach(context.Background())
	})
	closing.Go(func() {
		defer t.server.turn.last()()
		t.server.stop(context.Background())
	})
	closing.Wait()
	t.cancel()
}

// turn lets one call at a time change something.
type turn chan struct{}

// take waits for the turn and returns the function that ends it.
func (t turn) take(ctx context.Context) (func(), error) {
	select {
	case t <- struct{}{}:
		return func() { <-t }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// last takes the turn to close, going ahead without it when a call does not end.
func (t turn) last() func() {
	ctx, done := context.WithTimeout(context.Background(), closeWait)
	defer done()
	end, err := t.take(ctx)
	if err != nil {
		return func() {}
	}
	return end
}

// seconds returns a number of seconds as a duration.
func seconds(count float64) time.Duration {
	return time.Duration(count * float64(time.Second))
}
