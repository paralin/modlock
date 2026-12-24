package devtools

import (
	"cmp"
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/paralin/modlock/mcp"
	"github.com/paralin/modlock/source2/vconsole"
	"github.com/pkg/errors"
)

// restoreWait bounds how long closing the tools waits for the client to take
// its settings back.
const restoreWait = 3 * time.Second

// gameClient is the tools' connection to the game's client.
type gameClient struct {
	// turn lets one call at a time act on the client or its connection.
	turn

	// mu guards the fields below.
	mu sync.Mutex
	// session is the connection, or nil.
	session *vconsole.Session
	// launched is the console address of the client the tools launched last,
	// or empty.
	launched string
}

// current returns the connection.
func (g *gameClient) current() (*vconsole.Session, error) {
	// Take the connection there is.
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.session == nil {
		return nil, errors.New("no client is connected; start one with client_launch, or connect to one with client_attach")
	}

	// Refuse one whose client is gone.
	if err := g.session.Client().Err(); err != nil {
		return nil, errors.Wrap(err, "the client is gone; start one with client_launch, or connect to one with client_attach")
	}
	return g.session, nil
}

// connected keeps a new connection, or none.
func (g *gameClient) connected(session *vconsole.Session) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.session = session
}

// launch starts a client and connects to it.
func (g *gameClient) launch(ctx context.Context, launch vconsole.Launch) error {
	// Remember where its console is, in case ctx ends before it answers.
	g.mu.Lock()
	g.launched = vconsole.LocalAddress(launch.Port)
	g.mu.Unlock()

	// Start it.
	session, err := vconsole.Start(ctx, launch)
	if err != nil {
		return err
	}
	g.connected(session)
	return nil
}

// attach connects to the client at address, or without one to the client the
// tools launched last. It waits up to wait seconds for a client that is still
// starting.
func (g *gameClient) attach(ctx context.Context, address string, wait float64) error {
	// Find the console.
	g.mu.Lock()
	address = cmp.Or(address, g.launched, "127.0.0.1")
	g.mu.Unlock()

	// Connect at once, or as soon as the client runs commands.
	connect := vconsole.Attach
	if wait != 0 {
		limited, done := context.WithTimeoutCause(ctx, seconds(wait), errors.Errorf("no client ran commands at %s within %g s", address, wait))
		defer done()
		ctx, connect = limited, vconsole.AttachWhenReady
	}
	session, err := connect(ctx, address)
	if err != nil {
		return err
	}
	g.connected(session)
	return nil
}

// detach sets the client's settings back and closes the connection. It returns
// the variables it could not set back. Callers hold the turn, or are the last
// to use the client.
func (g *gameClient) detach(ctx context.Context) []vconsole.Set {
	// A client that is gone has nothing to set back.
	session, err := g.current()
	if err != nil {
		return nil
	}

	// Set back what it takes in time.
	ctx, done := context.WithTimeout(ctx, restoreWait)
	defer done()
	left := session.Changed()
	if restored, err := session.Restore(ctx); err == nil {
		left = restored.Left
	}

	// Let go of it.
	_ = session.Close()
	g.connected(nil)
	return left
}

// close detaches from the client once the call in progress ended, or took too
// long to.
func (g *gameClient) close() {
	defer g.last()()
	g.detach(context.Background())
}

// describe returns the connection's state for a result.
func (g *gameClient) describe() map[string]any {
	// Say why there is none.
	session, err := g.current()
	if err != nil {
		return map[string]any{"connected": false, "reason": err.Error()}
	}

	// Describe the client, and what the tools changed in it.
	client := session.Client()
	info := client.Info()
	described := map[string]any{
		"connected":    true,
		"address":      client.Address(),
		"game":         info.Executable,
		"log_sequence": client.Log().Last(),
	}
	if name := client.Map(); name != "" {
		described["map"] = name
	}
	if changed := settings(session.Changed()); len(changed) != 0 {
		described["changed_cvars"] = changed
	}
	return described
}

// settings returns variables' values by name.
func settings(sets []vconsole.Set) map[string]string {
	values := make(map[string]string, len(sets))
	for _, set := range sets {
		values[set.Name] = set.Value
	}
	return values
}

// act takes the client's turn and returns its connection, with the function
// that ends the turn.
func (g *gameClient) act(ctx context.Context) (*vconsole.Session, func(), error) {
	// Wait for the turn.
	end, err := g.take(ctx)
	if err != nil {
		return nil, nil, err
	}

	// Give it back when there is nothing to act on.
	session, err := g.current()
	if err != nil {
		end()
		return nil, nil, err
	}
	return session, end, nil
}

// registerClient adds the tools that act on the game's client.
func (t *Tools) registerClient(server *mcp.Server) {
	// Reach a client.
	mcp.AddTool(server, mcp.Tool{
		Name: "client_launch", Title: "Launch game client",
		Description: "Launch the Deadlock client with its developer console open to these tools, and join the dev server when one " +
			"runs. The client runs with -insecure, so it cannot join matchmaking until a person quits it and starts it again. " +
			"Deadlock must not be running yet. A launch takes a minute or more; if this call is cut short, call client_attach " +
			"to go on waiting for the same client.",
	}, t.clientLaunch)
	mcp.AddTool(server, mcp.Tool{
		Name: "client_attach", Title: "Connect to game client",
		Description: "Connect to a Deadlock client that is already running with its developer console open, such as one started with " +
			"-vconport. The console takes one connection, so close any other console program first.",
	}, t.clientAttach)

	// Use its console.
	mcp.AddTool(server, mcp.Tool{
		Name: "client_console", Title: "Run console commands",
		Description: "Run commands in the game client's developer console and return what they print, with any other line the game " +
			"logged meanwhile. Separate commands with semicolons or line breaks. The value of each variable a command sets is " +
			"kept for client_restore_cvars. Refuses to quit the game or to join a server off the local network.",
	}, t.clientConsole)
	mcp.AddTool(server, mcp.Tool{
		Name: "client_log", Title: "Read game client log", ReadOnly: true,
		Description: "Read the game client's own console log, newest last. Each line begins with its sequence. Pass the last one as " +
			"after to read only what is newer, and wait_seconds to wait for it. Script errors in a mod's interface appear in " +
			"the Panorama channel.",
	}, t.clientLog)
	mcp.AddTool(server, mcp.Tool{
		Name: "client_cvars", Title: "Read or set console variables",
		Description: "Search the game client's console variables and commands, read variables' current values, or set variables. A " +
			"value set here is kept for client_restore_cvars.",
	}, t.clientCvars)

	// Look at the game through it.
	mcp.AddTool(server, mcp.Tool{
		Name: "client_camera", Title: "Read or move camera",
		Description: "Read the game client's camera, or move it first. Needs a loaded map and sv_cheats 1, and noclip to stay in the " +
			"air. The third-person camera follows behind the player, so it ends up near the position asked for, not at it.",
	}, t.clientCamera)
	mcp.AddTool(server, mcp.Tool{
		Name: "client_screenshot", Title: "Take game screenshot",
		Description: "Take a picture of the game client with its interface, from the game itself, so nothing else on the screen shows. " +
			"Returns the picture, or saves it when given a path. Set r_drawpanorama to 0 first to leave the interface out.",
	}, t.clientScreenshot)

	// Leave it as it was.
	mcp.AddTool(server, mcp.Tool{
		Name: "client_restore_cvars", Title: "Restore console variables",
		Description: "Set every console variable these tools changed in the game client back to the value it had.",
	}, t.clientRestore)
	mcp.AddTool(server, mcp.Tool{
		Name: "client_quit", Title: "Quit game client", Destructive: true,
		Description: "Restore the console variables these tools changed, then quit the game client.",
	}, t.clientQuit)
}

// launchArgs are client_launch's arguments.
type launchArgs struct {
	// Join asks for the dev server or not, or is nil to join when one runs.
	Join *bool `json:"join,omitempty" doc:"Join the dev server. Default: true when one runs."`
	// Port is the TCP port for the client's console, or zero for a free one.
	Port int `json:"port,omitempty" min:"1" max:"65535" doc:"The TCP port for the client's console. Default: a free one."`
}

// clientLaunch starts the client and connects to it.
func (t *Tools) clientLaunch(ctx context.Context, args launchArgs) (*mcp.Result, error) {
	// Launch one client at a time.
	end, err := t.client.take(ctx)
	if err != nil {
		return nil, err
	}
	defer end()
	if _, err := t.client.current(); err == nil {
		return nil, errors.New("a client is already connected; quit it with client_quit first")
	}

	// Join the dev server when one runs.
	options := []string{"-console", "-condebug"}
	if args.Join == nil || *args.Join {
		address, err := t.server.address()
		if err != nil && args.Join != nil {
			return nil, err
		}
		if err == nil {
			options = append(options, "+connect", address)
		}
	}

	// Choose what launches it and where its console is.
	starter, err := t.config.Starter()
	if err != nil {
		return nil, err
	}
	port := args.Port
	if port == 0 {
		if port, err = vconsole.FreePort(); err != nil {
			return nil, err
		}
	}

	// Start it.
	if err := t.client.launch(ctx, vconsole.Launch{Starter: starter, Port: port, Options: options}); err != nil {
		return nil, err
	}
	return mcp.JSON(t.client.describe())
}

// attachArgs are client_attach's arguments.
type attachArgs struct {
	// Address is the console's host with an optional port, or empty for the
	// client launched last.
	Address string `json:"address,omitempty" doc:"The console's host, with a port unless it is 29000. Default: the client these tools launched last, or 127.0.0.1."`
	// WaitSeconds bounds the wait for a client that is still starting.
	WaitSeconds float64 `json:"wait_seconds,omitempty" min:"0" max:"300" doc:"How long to wait for a client that is still starting. Default: do not wait."`
}

// clientAttach connects to a running client.
func (t *Tools) clientAttach(ctx context.Context, args attachArgs) (*mcp.Result, error) {
	// Let go of the client held now, since a console takes one connection.
	end, err := t.client.take(ctx)
	if err != nil {
		return nil, err
	}
	defer end()
	left := t.client.detach(ctx)
	if err := t.client.attach(ctx, args.Address, args.WaitSeconds); err != nil {
		return nil, err
	}

	// Describe it, with what the last one kept.
	described := t.client.describe()
	if len(left) != 0 {
		described["not_restored_before"] = settings(left)
	}
	return mcp.JSON(described)
}

// cameraArgs are client_camera's arguments.
type cameraArgs struct {
	// Position is where to move the player's eye, or nil.
	Position *vconsole.Vector `json:"position,omitempty" doc:"Where to move the player's eye: x, y and z in units."`
	// Angles are where to look, or nil.
	Angles *vconsole.Vector `json:"angles,omitempty" doc:"Where to look: pitch, yaw and roll in degrees. A positive pitch looks down."`
	// RemoveIntro first ends the title view over the hideout.
	RemoveIntro bool `json:"remove_intro,omitempty" doc:"First end the title view that covers the hideout after it loads."`
}

// clientCamera moves the camera when asked, and reads it.
func (t *Tools) clientCamera(ctx context.Context, args cameraArgs) (*mcp.Result, error) {
	// Clear the view when asked to.
	session, end, err := t.client.act(ctx)
	if err != nil {
		return nil, err
	}
	defer end()
	described := map[string]any{}
	if args.RemoveIntro {
		removed, err := session.RemoveHideoutIntro(ctx)
		if err != nil {
			return nil, err
		}
		described["intro_removed"] = removed
	}

	// Move the camera, or only read it.
	var camera vconsole.Camera
	if args.Position != nil || args.Angles != nil {
		camera, err = session.SetCamera(ctx, args.Position, args.Angles)
	} else {
		camera, err = session.ReadCamera(ctx)
	}
	if err != nil {
		return nil, err
	}
	described["position"], described["angles"] = camera.Position, camera.Angles
	return mcp.JSON(described)
}

// screenshotArgs are client_screenshot's arguments.
type screenshotArgs struct {
	// Path is the file to save the picture to, or empty to return it.
	Path string `json:"path,omitempty" doc:"The .png or .jpg file to save the picture to, instead of returning it."`
	// Frames is how many frames to let pass first, or nil for the default.
	Frames *int `json:"frames,omitempty" min:"0" max:"600" doc:"How many frames to let pass first, so earlier commands show. Default: 3."`
}

// clientScreenshot takes a picture of the game.
func (t *Tools) clientScreenshot(ctx context.Context, args screenshotArgs) (*mcp.Result, error) {
	// Take the picture.
	session, end, err := t.client.act(ctx)
	if err != nil {
		return nil, err
	}
	defer end()
	frames := vconsole.DefaultSettleFrames
	if args.Frames != nil {
		frames = *args.Frames
	}
	picture, err := session.Screenshot(ctx, frames)
	if err != nil {
		return nil, err
	}

	// Save it, or return the game's own file.
	size := fmt.Sprintf("%dx%d", picture.Width, picture.Height)
	if args.Path == "" {
		return mcp.Text(size).AddImage("image/jpeg", picture.JPEG), nil
	}
	if err := picture.Save(args.Path); err != nil {
		return nil, err
	}
	return mcp.Text("saved " + size + " to " + args.Path), nil
}

// restored describes a restoration.
func restored(restoration *vconsole.Restoration) (*mcp.Result, error) {
	described := map[string]any{"restored": append([]string{}, restoration.Restored...)}
	if len(restoration.Left) != 0 {
		described["not_restored"] = settings(restoration.Left)
	}
	return mcp.JSON(described)
}

// clientRestore sets the client's variables back.
func (t *Tools) clientRestore(ctx context.Context, _ noArgs) (*mcp.Result, error) {
	// Restore them, and say which would not go back.
	session, end, err := t.client.act(ctx)
	if err != nil {
		return nil, err
	}
	defer end()
	restoration, err := session.Restore(ctx)
	if err != nil {
		return nil, err
	}
	return restored(restoration)
}

// clientQuit quits the client.
func (t *Tools) clientQuit(ctx context.Context, _ noArgs) (*mcp.Result, error) {
	// Quit, which sets the variables back first.
	session, end, err := t.client.act(ctx)
	if err != nil {
		return nil, err
	}
	defer end()
	restoration, err := session.Quit(ctx)
	if err != nil {
		return nil, err
	}

	// Let go of a client that is gone.
	_ = session.Close()
	t.client.connected(nil)
	return restored(restoration)
}
