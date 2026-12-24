// Package devtools are the MCP tools a mod author's assistant works with: they
// build a mod, run it in a local server or the sandbox, talk to it, drive the
// game's client over its own console, and read the game's files.
package devtools

import (
	"context"
	"sync"
	"time"

	"github.com/paralin/modlock/mcp"
)

// Instructions tell a client's model how the tools go together.
const Instructions = "These tools build, run and inspect a Deadlock mod.\n\n" +
	"Start with dev_start, which builds the project and runs it in a local server, or in the sandbox (no " +
	"game, one stand-in player) where the game is not installed. After editing sources, call mod_reload. " +
	"Nothing watches the files. Read what the mod logged with mod_log, and pass the sequence it ends with " +
	"as after to read only newer lines.\n\n" +
	"client_launch starts the Deadlock client with its developer console open and joins the dev server; " +
	"start the server first, because the game loads the mod's content only as it starts. That client runs " +
	"with -insecure and cannot join matchmaking until a person restarts it without the tools. " +
	"client_console, client_cvars, client_camera and client_screenshot then act on it. Console variables " +
	"changed through the tools are set back by client_restore_cvars, by client_quit, and when this server " +
	"ends.\n\n" +
	"vpk_list, kv3_read, panorama_decompile and studio_render read the installed game's files and need " +
	"nothing running. Use them to find the names of heroes, items, sounds, models and interface files a " +
	"mod refers to."

// Tools are the tools and what they run: at most one dev server and one
// connection to a client.
type Tools struct {
	// config supplies what the tools reach outside this package.
	config Config
	// ctx ends when the tools close, and the dev server with it.
	ctx context.Context
	// cancel ends ctx.
	cancel context.CancelFunc
	// journal keeps the dev servers' events.
	journal journal
	// server is the dev server. It has a turn of its own, so a slow
	// screenshot does not hold up a build.
	server devServer
	// client is the game's client, with a turn of its own.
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
	// Each may wait for a call still in progress, so close both at once.
	var closing sync.WaitGroup
	closing.Go(t.client.close)
	closing.Go(t.server.close)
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
	// Give the call in progress a moment to end.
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
