package devtools

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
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
	turn turn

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
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.session == nil {
		return nil, errors.New("no client is connected; start one with client_launch, or connect to one with client_attach")
	}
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

// detach sets the client's settings back and closes the connection. It returns
// the variables it could not set back. Callers hold the turn, or are the last
// to use the client.
func (g *gameClient) detach(ctx context.Context) []vconsole.Set {
	session, err := g.current()
	if err != nil {
		return nil
	}
	ctx, done := context.WithTimeout(ctx, restoreWait)
	defer done()
	left := session.Changed()
	if restored, err := session.Restore(ctx); err == nil {
		left = restored.Left
	}
	_ = session.Close()
	g.connected(nil)
	return left
}

// describe returns the connection's state for a result.
func (g *gameClient) describe() map[string]any {
	session, err := g.current()
	if err != nil {
		return map[string]any{"connected": false, "reason": err.Error()}
	}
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
	end, err := g.turn.take(ctx)
	if err != nil {
		return nil, nil, err
	}
	session, err := g.current()
	if err != nil {
		end()
		return nil, nil, err
	}
	return session, end, nil
}

// registerClient adds the tools that act on the game's client.
func (t *Tools) registerClient(server *mcp.Server) {
	mcp.AddTool(server, mcp.Tool{
		Name: "client_launch", Title: "Launch game client",
		Description: "Launch the Deadlock client with its developer console open to these tools, and join the dev server when one runs. The client runs with -insecure, so it cannot join matchmaking until a person quits it and starts it again. Deadlock must not be running yet. A launch takes a minute or more; if this call is cut short, call client_attach to go on waiting for the same client.",
	}, t.clientLaunch)
	mcp.AddTool(server, mcp.Tool{
		Name: "client_attach", Title: "Connect to game client",
		Description: "Connect to a Deadlock client that is already running with its developer console open, such as one started with -vconport. The console takes one connection, so close any other console program first.",
	}, t.clientAttach)
	mcp.AddTool(server, mcp.Tool{
		Name: "client_console", Title: "Run console commands",
		Description: "Run commands in the game client's developer console and return what they print, with any other line the game logged meanwhile. Separate commands with semicolons or line breaks. The value of each variable a command sets is kept for client_restore_cvars. Refuses to quit the game or to join a server off the local network.",
	}, t.clientConsole)
	mcp.AddTool(server, mcp.Tool{
		Name: "client_log", Title: "Read game client log", ReadOnly: true,
		Description: "Read the game client's own console log, newest last. Each line begins with its sequence. Pass the last one as after to read only what is newer, and wait_seconds to wait for it. Script errors in a mod's interface appear in the Panorama channel.",
	}, t.clientLog)
	mcp.AddTool(server, mcp.Tool{
		Name: "client_cvars", Title: "Read or set console variables",
		Description: "Search the game client's console variables and commands, read variables' current values, or set variables. A value set here is kept for client_restore_cvars.",
	}, t.clientCvars)
	mcp.AddTool(server, mcp.Tool{
		Name: "client_camera", Title: "Read or move camera",
		Description: "Read the game client's camera, or move it first. Needs a loaded map and sv_cheats 1, and noclip to stay in the air. The third-person camera follows behind the player, so it ends up near the position asked for, not at it.",
	}, t.clientCamera)
	mcp.AddTool(server, mcp.Tool{
		Name: "client_screenshot", Title: "Take game screenshot",
		Description: "Take a picture of the game client with its interface, from the game itself, so nothing else on the screen shows. Returns the picture, or saves it when given a path. Set r_drawpanorama to 0 first to leave the interface out.",
	}, t.clientScreenshot)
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
	Join *bool `json:"join,omitempty" doc:"Join the dev server. Default: true when one runs."`
	Port int   `json:"port,omitempty" min:"1" max:"65535" doc:"The TCP port for the client's console. Default: a free one."`
}

// clientLaunch starts the client and connects to it.
func (t *Tools) clientLaunch(ctx context.Context, args launchArgs) (*mcp.Result, error) {
	// Launch one client at a time.
	end, err := t.client.turn.take(ctx)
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

	// Start the client, remembering where its console is in case this call is
	// cut short.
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
	t.client.mu.Lock()
	t.client.launched = vconsole.LocalAddress(port)
	t.client.mu.Unlock()
	session, err := vconsole.Start(ctx, vconsole.Launch{Starter: starter, Port: port, Options: options})
	if err != nil {
		return nil, err
	}
	t.client.connected(session)
	return mcp.JSON(t.client.describe())
}

// attachArgs are client_attach's arguments.
type attachArgs struct {
	Address     string  `json:"address,omitempty" doc:"The console's host, with a port unless it is 29000. Default: the client these tools launched last, or 127.0.0.1."`
	WaitSeconds float64 `json:"wait_seconds,omitempty" min:"0" max:"300" doc:"How long to wait for a client that is still starting. Default: do not wait."`
}

// clientAttach connects to a running client.
func (t *Tools) clientAttach(ctx context.Context, args attachArgs) (*mcp.Result, error) {
	// Let go of the client held now, since a console takes one connection.
	end, err := t.client.turn.take(ctx)
	if err != nil {
		return nil, err
	}
	defer end()
	left := t.client.detach(ctx)

	// Connect to the one asked for.
	t.client.mu.Lock()
	address := cmp.Or(args.Address, t.client.launched, "127.0.0.1")
	t.client.mu.Unlock()
	var session *vconsole.Session
	if args.WaitSeconds != 0 {
		limited, done := context.WithTimeoutCause(ctx, seconds(args.WaitSeconds), errors.Errorf("no client ran commands at %s within %g s", address, args.WaitSeconds))
		defer done()
		session, err = vconsole.AttachWhenReady(limited, address)
	} else {
		session, err = vconsole.Attach(ctx, address)
	}
	if err != nil {
		return nil, err
	}
	t.client.connected(session)

	// Describe it, with what the last one kept.
	described := t.client.describe()
	if len(left) != 0 {
		described["not_restored_before"] = settings(left)
	}
	return mcp.JSON(described)
}

// consoleArgs are client_console's arguments.
type consoleArgs struct {
	Commands       string  `json:"commands" doc:"The commands, such as: sv_cheats 1; noclip"`
	TimeoutSeconds float64 `json:"timeout_seconds,omitempty" min:"0" max:"600" doc:"How long the commands may take. Default: 15."`
	QuietSeconds   float64 `json:"quiet_seconds,omitempty" min:"0" max:"60" doc:"Keep collecting output until none arrives for this long, for a command that goes on in later frames, such as a map load."`
}

// clientConsole runs console commands.
func (t *Tools) clientConsole(ctx context.Context, args consoleArgs) (*mcp.Result, error) {
	// Run them.
	session, end, err := t.client.act(ctx)
	if err != nil {
		return nil, err
	}
	defer end()
	ran, err := session.Run(ctx, args.Commands, vconsole.Execution{Timeout: seconds(args.TimeoutSeconds), Quiet: seconds(args.QuietSeconds)})
	if err != nil {
		return nil, err
	}

	// Print the output, then what went wrong.
	var lines []string
	for _, line := range ran.Lines {
		lines = append(lines, line.Text)
	}
	result := mcp.Text(strings.Join(lines, "\n"))
	result.IsError = !ran.Completed
	if notes := remarks(ran); len(notes) != 0 {
		result.AddText(strings.Join(notes, "\n"))
	}
	return result, nil
}

// clientLogArgs are client_log's arguments.
type clientLogArgs struct {
	After       uint64  `json:"after,omitempty" doc:"Read only lines with a higher sequence."`
	Channel     string  `json:"channel,omitempty" doc:"Read only one channel, such as Panorama."`
	Contains    string  `json:"contains,omitempty" doc:"Read only lines with this text, whatever its case."`
	MinSeverity string  `json:"min_severity,omitempty" enum:"more_detailed,detailed,message,warning,assert,error" doc:"Read only lines at least this serious."`
	NoHistory   bool    `json:"no_history,omitempty" doc:"Leave out what the client logged before the tools connected."`
	Limit       int     `json:"limit,omitempty" min:"1" max:"1000" doc:"The most lines to return, the newest ones. Default: 100."`
	WaitSeconds float64 `json:"wait_seconds,omitempty" min:"0" max:"600" doc:"How long to wait for a line when there is none yet."`
}

// clientLog reads the client's log. It takes no turn, so it answers while a
// command runs.
func (t *Tools) clientLog(ctx context.Context, args clientLogArgs) (*mcp.Result, error) {
	// Choose the lines.
	session, err := t.client.current()
	if err != nil {
		return nil, err
	}
	filter := vconsole.Filter{After: args.After, Channel: args.Channel, Contains: args.Contains, NoHistory: args.NoHistory}
	if args.MinSeverity != "" {
		if filter.MinSeverity, err = vconsole.ParseSeverity(args.MinSeverity); err != nil {
			return nil, err
		}
	}

	// Wait for the first one, without failing when none comes.
	client := session.Client()
	if args.WaitSeconds != 0 {
		limited, done := context.WithTimeout(ctx, seconds(args.WaitSeconds))
		defer done()
		if _, err := client.WaitForLine(limited, filter); err != nil && limited.Err() == nil {
			return nil, err
		}
	}
	limit := args.Limit
	if limit == 0 {
		limit = defaultLines
	}
	chosen := client.Log().Newest(vconsole.LogCapacity, filter)
	omitted := max(0, len(chosen)-limit)

	// Print them.
	var lines []string
	for _, line := range chosen[omitted:] {
		lines = append(lines, fmt.Sprintf("%d %s [%s] %s", line.Sequence, line.Severity, line.Channel, line.Text))
	}
	return logResult(lines, omitted, client.Log().Last()), nil
}

// cvarsArgs are client_cvars's arguments.
type cvarsArgs struct {
	Search string            `json:"search,omitempty" doc:"List the variables and commands whose name or help holds this text."`
	Names  []string          `json:"names,omitempty" doc:"Read these variables' current values."`
	Set    map[string]string `json:"set,omitempty" doc:"Set variables, by name."`
	Limit  int               `json:"limit,omitempty" min:"1" max:"500" doc:"The most search results. Default: 50."`
}

// cvar is a console variable or command in a result.
type cvar struct {
	Name    string   `json:"name"`
	Value   string   `json:"value,omitempty"`
	Default string   `json:"default,omitempty"`
	Min     string   `json:"min,omitempty"`
	Max     string   `json:"max,omitempty"`
	Enum    []string `json:"values,omitempty"`
	Command bool     `json:"command,omitempty"`
	Hidden  bool     `json:"hidden,omitempty"`
	Help    string   `json:"help,omitempty"`
}

// clientCvars sets, reads and searches console variables, in that order.
func (t *Tools) clientCvars(ctx context.Context, args cvarsArgs) (*mcp.Result, error) {
	// Search what the client listed as it connected, which takes no turn.
	if args.Search == "" && len(args.Names) == 0 && len(args.Set) == 0 {
		return nil, errors.New("give search, names or set")
	}
	described := map[string]any{}
	if args.Search != "" {
		session, err := t.client.current()
		if err != nil {
			return nil, err
		}
		found, omitted := search(session.Client().ConVars(), args.Search, cmp.Or(args.Limit, 50))
		described["found"] = found
		if omitted != 0 {
			described["left_out"] = omitted
		}
	}
	if len(args.Names) == 0 && len(args.Set) == 0 {
		return mcp.JSON(described)
	}

	// Set the variables in the order of their names, which is the same each
	// time.
	session, end, err := t.client.act(ctx)
	if err != nil {
		return nil, err
	}
	defer end()
	var sets []vconsole.Set
	for name, value := range args.Set {
		sets = append(sets, vconsole.Set{Name: name, Value: value})
	}
	slices.SortFunc(sets, func(a, b vconsole.Set) int { return cmp.Compare(a.Name, b.Name) })
	values := map[string]string{}
	if len(sets) != 0 {
		if values, err = session.Set(ctx, sets...); err != nil {
			return nil, err
		}
	}

	// Read the others, and name those the game does not have.
	read, err := session.Get(ctx, args.Names...)
	if err != nil {
		return nil, err
	}
	for name, value := range read {
		values[name] = value
	}
	unknown := missing(values, slices.Concat(args.Names, names(sets)))
	described["values"] = values
	if len(unknown) != 0 {
		described["unknown"] = unknown
	}
	return mcp.JSON(described)
}

// remarks explains what went wrong while running console commands.
func remarks(ran *vconsole.Result) []string {
	// Report unknown commands, value mismatches and cut or timed-out output.
	var notes []string
	if len(ran.Unknown) != 0 {
		notes = append(notes, "the game has no command "+strings.Join(ran.Unknown, ", "))
	}
	for _, mismatch := range ran.Mismatches {
		notes = append(notes, fmt.Sprintf("%s holds %q, not %q", mismatch.Name, mismatch.Value, mismatch.Asked))
	}
	switch {
	case !ran.Completed:
		notes = append(notes, "the game did not finish the commands in time; it runs them only while it draws, and not while a map loads")
	case ran.Cut:
		notes = append(notes, "the output still went on when the time ran out")
	}
	return notes
}

// missing returns each variable in asked that has no entry in values, once.
func missing(values map[string]string, asked []string) []string {
	var unknown []string
	for _, name := range asked {
		if _, ok := values[name]; !ok && !slices.Contains(unknown, name) {
			unknown = append(unknown, name)
		}
	}
	return unknown
}

// names returns the names of variables.
func names(sets []vconsole.Set) []string {
	list := make([]string, len(sets))
	for i, set := range sets {
		list[i] = set.Name
	}
	return list
}

// search returns up to limit of the entries whose name holds text and then of
// those whose help does, and how many more there are.
func search(entries []vconsole.ConVar, text string, limit int) ([]cvar, int) {
	text = strings.ToLower(text)
	var named, helped []cvar
	for _, entry := range entries {
		found := cvar{
			Name: entry.Name, Value: entry.Value, Default: entry.Default, Min: entry.Min, Max: entry.Max,
			Enum: entry.Enum, Command: entry.Command, Hidden: entry.Hidden(), Help: entry.Help,
		}
		switch {
		case strings.Contains(strings.ToLower(entry.Name), text):
			named = append(named, found)
		case strings.Contains(strings.ToLower(entry.Help), text):
			helped = append(helped, found)
		}
	}
	byName := func(a, b cvar) int { return cmp.Compare(a.Name, b.Name) }
	slices.SortFunc(named, byName)
	slices.SortFunc(helped, byName)
	found := slices.Concat(named, helped)
	shown := min(limit, len(found))
	return append([]cvar{}, found[:shown]...), len(found) - shown
}

// cameraArgs are client_camera's arguments.
type cameraArgs struct {
	Position    *vconsole.Vector `json:"position,omitempty" doc:"Where to move the player's eye: x, y and z in units."`
	Angles      *vconsole.Vector `json:"angles,omitempty" doc:"Where to look: pitch, yaw and roll in degrees. A positive pitch looks down."`
	RemoveIntro bool             `json:"remove_intro,omitempty" doc:"First end the title view that covers the hideout after it loads."`
}

// clientCamera moves the camera when asked, and reads it.
func (t *Tools) clientCamera(ctx context.Context, args cameraArgs) (*mcp.Result, error) {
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
	Path   string `json:"path,omitempty" doc:"The .png or .jpg file to save the picture to, instead of returning it."`
	Frames *int   `json:"frames,omitempty" min:"0" max:"600" doc:"How many frames to let pass first, so earlier commands show. Default: 3."`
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
	session, end, err := t.client.act(ctx)
	if err != nil {
		return nil, err
	}
	defer end()
	restoration, err := session.Quit(ctx)
	if err != nil {
		return nil, err
	}
	_ = session.Close()
	t.client.connected(nil)
	return restored(restoration)
}
