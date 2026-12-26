package devtools

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	modcli "github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/mcp"
	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/session"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm/ui"
	"github.com/pkg/errors"
)

// maxBuildOutput is the most of a build's output a result carries, from its
// end.
const maxBuildOutput = 16 << 10

// evalWait is how long a mod may take to answer mod_eval by default.
const evalWait = 15 * time.Second

// startWait is how long dev_start waits for the mod by default, which a game
// server's first map load can take most of.
const startWait = 90 * time.Second

// devServer is the tools' dev server.
type devServer struct {
	// turn lets one call at a time build, start, stop, reload or act on the
	// mod.
	turn turn

	// mu guards run.
	mu sync.Mutex
	// run is the current server, the last one once it ended, or nil before
	// the first.
	run *run
}

// run is one dev server, from its start to its end.
type run struct {
	// project is the project it runs.
	project *project.Project
	// log is the file with the game server's console output.
	log string
	// started is the server, or nil until it started.
	started *Started
	// cancel ends a server that is still starting.
	cancel context.CancelFunc
	// screens follows what the mod shows each player.
	screens *session.Screens
	// done closes when the server ended, after err is set.
	done chan struct{}
	err  error

	// mu guards the fields below.
	mu sync.Mutex
	// ready is set once players can join, and mapName is the map they join.
	ready   bool
	mapName string
	// mods holds each mod's state: running, or how it failed.
	mods map[string]string
	// newest is the mod that started or reloaded last.
	newest string
	// players holds each player's name by slot.
	players map[int32]string
	// calls receive the answer to each mod_eval in progress, by its ID.
	calls map[string]chan *control.ModCallResult
	// lastCall numbers the calls.
	lastCall uint64
	// changed closes when a field above changes.
	changed chan struct{}
}

// failedState starts the state of a mod that failed, before why.
const failedState = "failed: "

// follow keeps the state one event changes.
func (r *run) follow(event *control.HostEvent) {
	r.screens.Handle(event)
	r.mu.Lock()
	defer r.mu.Unlock()
	switch body := event.GetBody().(type) {
	case *control.HostEvent_Ready:
		r.ready, r.mapName = true, body.Ready.GetMap()
	case *control.HostEvent_Started:
		r.mods[body.Started.GetMod()] = "running"
		r.newest = body.Started.GetMod()
	case *control.HostEvent_Failed:
		// The server's own failures name no mod.
		if body.Failed.GetMod() == "" {
			return
		}

		// A failed reload leaves the old build running, and the server does
		// not say so.
		r.mods[body.Failed.GetMod()] = failedState + body.Failed.GetError()
	case *control.HostEvent_Joined:
		r.players[body.Joined.GetSlot()] = body.Joined.GetName()
	case *control.HostEvent_Left:
		delete(r.players, body.Left.GetSlot())
	case *control.HostEvent_Called:
		if answer := r.calls[body.Called.GetId()]; answer != nil {
			answer <- body.Called
			delete(r.calls, body.Called.GetId())
		}
		return
	default:
		return
	}
	close(r.changed)
	r.changed = make(chan struct{})
}

// ended reports whether the server ended.
func (r *run) ended() bool {
	select {
	case <-r.done:
		return true
	default:
		return false
	}
}

// settle waits until the mod in the project started or failed and players can
// join, the server ended, or ctx did.
func (r *run) settle(ctx context.Context) {
	for {
		r.mu.Lock()
		settled := r.ready && r.mods[r.project.Manifest.GetSlug()] != ""
		changed := r.changed
		r.mu.Unlock()
		if settled {
			return
		}
		select {
		case <-changed:
		case <-r.done:
			return
		case <-ctx.Done():
			return
		}
	}
}

// current returns the running server.
func (d *devServer) current() (*run, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	switch {
	case d.run == nil:
		return nil, errors.New("no dev server is running; start one with dev_start")
	case d.run.ended():
		if d.run.err != nil {
			return nil, errors.Wrap(d.run.err, "the dev server stopped; start it again with dev_start")
		}
		return nil, errors.New("the dev server has stopped; start it again with dev_start")
	}
	return d.run, nil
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
	running.started.Stop()
	select {
	case <-running.done:
	case <-ctx.Done():
	}
	return true
}

// registerServer adds the tools that act on the mod and its server.
func (t *Tools) registerServer(server *mcp.Server) {
	mcp.AddTool(server, mcp.Tool{
		Name: "mod_build", Title: "Build mod",
		Description: "Check and build a mod project without running it. Returns the problems found, each with its file and line.",
	}, t.modBuild)
	mcp.AddTool(server, mcp.Tool{
		Name: "dev_start", Title: "Start dev server",
		Description: "Build a mod project and run it in a local Deadlock server, or in the sandbox (no game, one stand-in player) where the game is not installed. Returns once the mod started or failed. Launches no client; use client_launch after it.",
	}, t.devStart)
	mcp.AddTool(server, mcp.Tool{
		Name: "dev_stop", Title: "Stop dev server", Destructive: true,
		Description: "Stop the dev server or sandbox. Players on it are disconnected.",
	}, t.devStop)
	mcp.AddTool(server, mcp.Tool{
		Name: "mod_reload", Title: "Rebuild and reload mod",
		Description: "Build the running project again and replace the running mod with the result, keeping the server and its players. A failed build leaves the old one running. Returns once the new build started or failed.",
	}, t.modReload)
	mcp.AddTool(server, mcp.Tool{
		Name: "mod_log", Title: "Read mod log", ReadOnly: true,
		Description: "Read what happened in the dev server, newest last: the mod's log lines, starts, failures, messages shown to players, chat, joins and slow frames. Each line begins with its sequence. Pass the last one as after to read only what is newer, and wait_seconds to wait for it.",
	}, t.modLog)
	mcp.AddTool(server, mcp.Tool{
		Name: "mod_eval", Title: "Run code in mod",
		Description: "Run one line of code in the running mod at its language's console and return what it prints. Only mods written in Python have a console. For example: modlock.players()",
	}, t.modEval)
	mcp.AddTool(server, mcp.Tool{
		Name: "sandbox_input", Title: "Act as the player",
		Description: "Act as a player in the running mod: send a chat command, press a button in the mod's interface, or change one of its inputs. Give exactly one. In the sandbox the stand-in player acts; in a game server the first connected player does, and only commands and presses reach it. Read the ids of buttons and inputs with status and its interface argument, and what the mod did with mod_log.",
	}, t.sandboxInput)
	mcp.AddTool(server, mcp.Tool{
		Name: "status", Title: "Status", ReadOnly: true,
		Description: "Report the dev server, its mods and players, and the connection to the game's client. With interface, also what the mods show on a player's screen.",
	}, t.status)
}

// openProject opens the project in dir, or the default one.
func (t *Tools) openProject(dir string) (*project.Project, error) {
	if dir == "" {
		dir = t.config.Project
	}
	opened, err := project.Open(dir)
	if err != nil {
		return nil, err
	}
	opened.Stock = t.config.Stock
	return opened, nil
}

// problem is one mistake a build found.
type problem struct {
	File    string `json:"file"`
	Line    uint32 `json:"line,omitempty"`
	Column  uint32 `json:"column,omitempty"`
	Message string `json:"message"`
	Source  string `json:"source,omitempty"`
	Code    string `json:"code,omitempty"`
}

// buildError is a build that failed.
type buildError struct {
	err    error
	output []byte
}

// Error describes the failure, its problems and the end of the tools' output.
func (e *buildError) Error() string {
	// Name each problem as JSON, for a file and line to open.
	text := "the build failed: " + e.err.Error()
	var checked *project.CheckError
	if errors.As(e.err, &checked) {
		for _, found := range checked.Diagnostics {
			line, _ := json.Marshal(problem{
				File: found.GetFile(), Line: found.GetLine(), Column: found.GetColumn(),
				Message: found.GetMessage(), Source: found.GetSource(), Code: found.GetCode(),
			})
			text += "\n" + string(line)
		}
		if len(checked.Diagnostics) != 0 {
			return text
		}
	}

	// Without located problems, the output says what went wrong.
	if output := strings.TrimSpace(string(e.output[max(0, len(e.output)-maxBuildOutput):])); output != "" {
		text += "\n" + output
	}
	return text
}

// build builds the project, for release as players run it.
func build(ctx context.Context, opened *project.Project, release bool) error {
	mode := project.Dev
	if release {
		mode = project.Release
	}
	var output bytes.Buffer
	if err := opened.Build(ctx, &output, mode); err != nil {
		return &buildError{err: err, output: output.Bytes()}
	}
	return nil
}

// buildArgs are mod_build's arguments.
type buildArgs struct {
	Project string `json:"project,omitempty" doc:"The project's directory. Default: the directory this server was started for."`
	Release bool   `json:"release,omitempty" doc:"Build as modlock publish does, which is slower."`
}

// modBuild builds a project.
func (t *Tools) modBuild(ctx context.Context, args buildArgs) (*mcp.Result, error) {
	end, err := t.server.turn.take(ctx)
	if err != nil {
		return nil, err
	}
	defer end()
	opened, err := t.openProject(args.Project)
	if err != nil {
		return nil, err
	}
	if err := build(ctx, opened, args.Release); err != nil {
		return nil, err
	}
	return mcp.JSON(map[string]any{"mod": opened.Manifest.GetSlug(), "built": opened.Output()})
}

// startArgs are dev_start's arguments.
type startArgs struct {
	Project     string   `json:"project,omitempty" doc:"The project's directory. Default: the directory this server was started for."`
	Sandbox     bool     `json:"sandbox,omitempty" doc:"Use the sandbox even where the game is installed. It starts in a moment, and most of what needs the game's world does nothing in it."`
	Release     bool     `json:"release,omitempty" doc:"Build as modlock publish does, which is slower."`
	Args        []string `json:"args,omitempty" doc:"Words for the mod's onStart handlers."`
	Port        uint     `json:"port,omitempty" max:"65535" doc:"The game server's UDP port."`
	WaitSeconds *float64 `json:"wait_seconds,omitempty" min:"0" max:"600" doc:"How long to wait for the mod to start. The server keeps starting after it. Default: 90."`
}

// devStart builds a project and starts a server with it.
func (t *Tools) devStart(ctx context.Context, args startArgs) (*mcp.Result, error) {
	// Run one server at a time.
	end, err := t.server.turn.take(ctx)
	if err != nil {
		return nil, err
	}
	defer end()
	if _, err := t.server.current(); err == nil {
		return nil, errors.New("a dev server is already running; use mod_reload to load your changes, or dev_stop first")
	}

	// Build the mod.
	opened, err := t.openProject(args.Project)
	if err != nil {
		return nil, err
	}
	if err := build(ctx, opened, args.Release); err != nil {
		return nil, err
	}

	// Start the server, which outlives this call once it has started.
	r := &run{
		project: opened,
		log:     filepath.Join(opened.Output(), "server.log"),
		screens: session.NewScreens(0),
		done:    make(chan struct{}),
		mods:    map[string]string{},
		players: map[int32]string{},
		calls:   map[string]chan *control.ModCallResult{},
		changed: make(chan struct{}),
	}
	running, cancel := context.WithCancel(t.ctx)
	abandon := context.AfterFunc(ctx, cancel)
	port := args.Port
	if port == 0 {
		port = t.config.Port
	}
	started, err := t.config.Start(running, Start{
		Build: opened.Output(), Log: r.log, Port: port, Sandbox: args.Sandbox, Args: args.Args,
		Events: func(event *control.HostEvent) {
			t.journal.record(event)
			r.follow(event)
		},
	})
	if err != nil {
		cancel()
		return nil, err
	}
	abandon()
	r.started, r.cancel = started, cancel
	go func() {
		r.err = started.Wait()
		cancel()
		close(r.done)
	}()
	t.server.mu.Lock()
	t.server.run = r
	t.server.mu.Unlock()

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
	result, err := mcp.JSON(r.describe())
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	result.IsError = strings.HasPrefix(r.mods[opened.Manifest.GetSlug()], failedState)
	return result, nil
}

// describe returns the server's state for a result.
func (r *run) describe() map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	state := "starting"
	switch {
	case r.ended():
		state = "stopped"
	case r.ready:
		state = "running"
	}
	described := map[string]any{
		"state":   state,
		"project": r.project.Dir,
		"mods":    maps.Clone(r.mods),
		"players": maps.Clone(r.players),
	}
	if r.ended() && r.err != nil {
		described["error"] = r.err.Error()
	}
	if r.mapName != "" {
		described["map"] = r.mapName
	}
	if r.started.Sandbox != "" {
		described["sandbox"] = r.started.Sandbox
	} else {
		described["address"], described["server_log"] = r.started.Address, r.log
	}
	return described
}

// noArgs are the arguments of a tool that takes none.
type noArgs struct{}

// devStop stops the server.
func (t *Tools) devStop(ctx context.Context, _ noArgs) (*mcp.Result, error) {
	end, err := t.server.turn.take(ctx)
	if err != nil {
		return nil, err
	}
	defer end()
	if !t.server.stop(ctx) {
		return mcp.Text("no dev server was running"), nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return mcp.Text("the dev server stopped"), nil
}

// reloadArgs are mod_reload's arguments.
type reloadArgs struct {
	Release bool `json:"release,omitempty" doc:"Build as modlock publish does, which is slower."`
}

// reloadWait is how long a reload may take.
const reloadWait = time.Minute

// modReload builds the running project and reloads it.
func (t *Tools) modReload(ctx context.Context, args reloadArgs) (*mcp.Result, error) {
	// Build it. The manifest may have changed too.
	end, err := t.server.turn.take(ctx)
	if err != nil {
		return nil, err
	}
	defer end()
	r, err := t.server.current()
	if err != nil {
		return nil, err
	}
	opened, err := t.openProject(r.project.Dir)
	if err != nil {
		return nil, err
	}
	slug := opened.Manifest.GetSlug()
	if running := r.project.Manifest.GetSlug(); slug != running {
		return nil, errors.Errorf("the mod's slug changed from %s to %s; start it with dev_stop and dev_start", running, slug)
	}
	if err := build(ctx, opened, args.Release); err != nil {
		return nil, err
	}

	// Reload it, and wait for the server to say how that went.
	after := t.journal.sequence()
	limited, done, err := r.reload(ctx, opened.Output(), reloadWait)
	if err != nil {
		return nil, err
	}
	defer done()
	stop := context.AfterFunc(t.ctx, done)
	defer stop()

	// Wait for the mod to report whether the reload succeeded.
	entries, _ := t.journal.await(limited, 1, after, func(e *entry) bool {
		return e.mod == slug && (e.kind == "started" || e.kind == "failed")
	})
	switch {
	case len(entries) == 0 && r.ended():
		return nil, errors.New("the dev server stopped during the reload")
	case len(entries) == 0:
		return nil, errors.New("the server did not say within a minute whether the mod reloaded; look at mod_log")
	case entries[0].kind == "failed":
		return nil, errors.Errorf("%s did not reload: %s", slug, entries[0].text)
	}
	return mcp.Text(slug + " reloaded; its log continues after sequence " + strconv.FormatUint(after, 10)), nil
}

// logArgs are mod_log's arguments.
type logArgs struct {
	After       uint64   `json:"after,omitempty" doc:"Read only lines with a higher sequence."`
	Kinds       []string `json:"kinds,omitempty" doc:"Read only these kinds: ready, started, failed, log, message, chat, player, command_failed, slow_frame, refused."`
	Mod         string   `json:"mod,omitempty" doc:"Read only one mod's lines."`
	Contains    string   `json:"contains,omitempty" doc:"Read only lines with this text, whatever its case."`
	Limit       int      `json:"limit,omitempty" min:"1" max:"1000" doc:"The most lines to return, the newest ones. Default: 100."`
	WaitSeconds float64  `json:"wait_seconds,omitempty" min:"0" max:"600" doc:"How long to wait for a line when there is none yet."`
}

// defaultLines is how many lines the log tools return by default.
const defaultLines = 100

// modLog reads the journal.
func (t *Tools) modLog(ctx context.Context, args logArgs) (*mcp.Result, error) {
	// Choose the lines.
	limit := args.Limit
	if limit == 0 {
		limit = defaultLines
	}
	contains := strings.ToLower(args.Contains)
	limited, done := context.WithTimeout(ctx, seconds(args.WaitSeconds))
	defer done()
	entries, omitted := t.journal.await(limited, limit, args.After, func(e *entry) bool {
		return (len(args.Kinds) == 0 || slices.Contains(args.Kinds, e.kind)) &&
			(args.Mod == "" || e.mod == args.Mod) &&
			strings.Contains(strings.ToLower(e.text), contains)
	})

	// Print them.
	lines := make([]string, len(entries))
	for i := range entries {
		lines[i] = entries[i].String()
	}
	return logResult(lines, omitted, t.journal.sequence()), nil
}

// logResult returns a log's chosen lines, after how many older ones were left
// out, or says there are none so far.
func logResult(lines []string, omitted int, last uint64) *mcp.Result {
	if len(lines) == 0 {
		return mcp.Text("no such lines up to sequence " + strconv.FormatUint(last, 10))
	}
	if omitted != 0 {
		lines = append([]string{"(" + strconv.Itoa(omitted) + " older lines left out)"}, lines...)
	}
	return mcp.Text(strings.Join(lines, "\n"))
}

// evalArgs are mod_eval's arguments.
type evalArgs struct {
	Code           string  `json:"code" doc:"The line of code."`
	Mod            string  `json:"mod,omitempty" doc:"The mod to run it in. Default: the one that started last."`
	TimeoutSeconds float64 `json:"timeout_seconds,omitempty" min:"0" max:"600" doc:"How long to wait for the answer. Default: 15."`
}

// modEval runs a line of code in a mod.
func (t *Tools) modEval(ctx context.Context, args evalArgs) (*mcp.Result, error) {
	// Find the mod.
	end, err := t.server.turn.take(ctx)
	if err != nil {
		return nil, err
	}
	defer end()
	r, err := t.server.current()
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	if args.Mod == "" {
		args.Mod = r.newest
	}
	r.mu.Unlock()
	if args.Mod == "" {
		return nil, errors.New("no mod has started yet")
	}

	// Run the line and wait for what it shows.
	wait := evalWait
	if args.TimeoutSeconds != 0 {
		wait = seconds(args.TimeoutSeconds)
	}
	result, err := r.call(ctx, wait, &control.ModCall{Mod: args.Mod, Service: "console", Method: "run", Payload: []byte(strings.TrimSpace(args.Code))})
	if err != nil {
		return nil, err
	}

	// Report a console error, or return the printed output.
	if failure := result.GetError(); strings.Contains(failure, "serves no service") {
		return nil, errors.Errorf("%s has no console; only a mod written in Python has one", args.Mod)
	} else if failure != "" {
		return nil, errors.New(failure)
	}
	return mcp.Text(strings.TrimRight(string(result.GetPayload()), "\n")), nil
}

// inputArgs are sandbox_input's arguments.
type inputArgs struct {
	Command string      `json:"command,omitempty" doc:"A chat command, such as /hello."`
	Press   *pressArgs  `json:"press,omitempty" doc:"A button to press."`
	Change  *changeArgs `json:"change,omitempty" doc:"An input to change, in the sandbox only."`
}

// pressArgs name a button, or a press a layout's script sends.
type pressArgs struct {
	Mod     string `json:"mod,omitempty" doc:"The mod that shows it. Default: the one that started last."`
	Node    string `json:"node" doc:"The button's id, or the layout's."`
	Action  string `json:"action,omitempty" doc:"The name of the press a layout's script sends."`
	Payload string `json:"payload,omitempty" doc:"The JSON text a layout's press carries."`
}

// changeArgs name an input and the value to give it.
type changeArgs struct {
	Mod    string   `json:"mod,omitempty" doc:"The mod that shows it. Default: the one that started last."`
	Node   string   `json:"node" doc:"The input's id."`
	Text   *string  `json:"text,omitempty" doc:"A text entry's text."`
	Number *float32 `json:"number,omitempty" doc:"A slider's value."`
	On     *bool    `json:"on,omitempty" doc:"A toggle's state."`
	Choice *uint32  `json:"choice,omitempty" doc:"The index of a dropdown's option."`
}

// sandboxInput passes a player's input to the mods.
func (t *Tools) sandboxInput(ctx context.Context, args inputArgs) (*mcp.Result, error) {
	// Find the server.
	end, err := t.server.turn.take(ctx)
	if err != nil {
		return nil, err
	}
	defer end()
	r, err := t.server.current()
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	newest := r.newest
	r.mu.Unlock()

	// Read the one input given.
	input, err := args.input(newest)
	if err != nil {
		return nil, err
	}

	// Pass it on. A mod answers with its next frame.
	after := t.journal.sequence()
	if refused := r.started.Input(ctx, input); refused != "" {
		return nil, errors.New(refused)
	}
	return mcp.Text("sent; what the mod does follows in mod_log after sequence " + strconv.FormatUint(after, 10)), nil
}

// reload sends a reload to the server and returns a context that ends after
// wait, when ctx ends, or when the server stops.
func (r *run) reload(ctx context.Context, output string, wait time.Duration) (context.Context, context.CancelFunc, error) {
	// Ask the server to reload before starting the wait.
	if err := r.started.Reload(ctx, output); err != nil {
		return nil, nil, err
	}
	limited, done := context.WithTimeout(ctx, wait)
	go func() {
		select {
		case <-r.done:
			done()
		case <-limited.Done():
		}
	}()
	return limited, done, nil
}

// call sends call to the server and waits up to wait for its answer.
func (r *run) call(ctx context.Context, wait time.Duration, call *control.ModCall) (*control.ModCallResult, error) {
	// Register a one-shot slot for the answer and remove it on return.
	answer := make(chan *control.ModCallResult, 1)
	r.mu.Lock()
	r.lastCall++
	id := "eval-" + strconv.FormatUint(r.lastCall, 10)
	r.calls[id] = answer
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		delete(r.calls, id)
	}()

	// Send the call and wait for its answer, server exit or deadline.
	limited, done := context.WithTimeout(ctx, wait)
	defer done()
	call.Id = id
	if err := r.started.Call(limited, call); err != nil {
		return nil, err
	}
	select {
	case result := <-answer:
		return result, nil
	case <-r.done:
		return nil, errors.New("the dev server stopped before the mod answered")
	case <-limited.Done():
		return nil, errors.Errorf("%s did not answer within %s", call.GetMod(), wait)
	}
}

// input returns the one player input described by args.
func (args inputArgs) input(newest string) (*modcli.Input, error) {
	// Collect each populated input variant and require exactly one.
	var inputs []*modcli.Input
	if args.Command != "" {
		inputs = append(inputs, &modcli.Input{Body: &modcli.Input_Command{Command: args.Command}})
	}
	if press := args.Press; press != nil {
		inputs = append(inputs, &modcli.Input{Body: &modcli.Input_Press{Press: &modcli.Press{
			Mod: orNewest(press.Mod, newest), Node: press.Node, Action: press.Action, Payload: press.Payload,
		}}})
	}
	if args.Change != nil {
		change, err := args.Change.input(newest)
		if err != nil {
			return nil, err
		}
		inputs = append(inputs, change)
	}
	if len(inputs) != 1 {
		return nil, errors.New("give exactly one of command, press and change")
	}
	return inputs[0], nil
}

// orNewest returns the mod named, or the newest one when none is.
func orNewest(mod, newest string) string {
	if mod == "" {
		return newest
	}
	return mod
}

// input returns the change as the player's input.
func (c *changeArgs) input(newest string) (*modcli.Input, error) {
	event := &ui.UiInputEvent{Node: c.Node}
	values := 0
	if c.Text != nil {
		event.Value = &ui.UiInputEvent_Text{Text: *c.Text}
		values++
	}
	if c.Number != nil {
		event.Value = &ui.UiInputEvent_Number{Number: *c.Number}
		values++
	}
	if c.On != nil {
		event.Value = &ui.UiInputEvent_On{On: *c.On}
		values++
	}
	if c.Choice != nil {
		event.Value = &ui.UiInputEvent_Choice{Choice: *c.Choice}
		values++
	}
	if values != 1 {
		return nil, errors.New("give a change exactly one of text, number, on and choice")
	}
	return &modcli.Input{Body: &modcli.Input_Change{Change: &modcli.Change{Mod: orNewest(c.Mod, newest), Event: event}}}, nil
}

// statusArgs are status's arguments.
type statusArgs struct {
	Interface bool `json:"interface,omitempty" doc:"Include the nodes of the mods' interfaces on the first player's screen, without their styles."`
}

// status describes the server and the client. It takes no turn, so it answers
// while they work.
func (t *Tools) status(_ context.Context, args statusArgs) (*mcp.Result, error) {
	// Describe the server, or the last one.
	t.server.mu.Lock()
	r := t.server.run
	t.server.mu.Unlock()
	described := map[string]any{
		"server":       map[string]any{"state": "none"},
		"client":       t.client.describe(),
		"log_sequence": t.journal.sequence(),
	}
	if r != nil {
		described["server"] = r.describe()
	}

	// Add the screen.
	if args.Interface && r != nil {
		shown := map[string][]map[string]any{}
		screen, _ := r.screens.Screen()
		for _, tree := range screen.GetTrees() {
			for _, node := range tree.GetNodes() {
				described, err := describeNode(node)
				if err != nil {
					return nil, errors.Wrapf(err, "encode %s's node %s", tree.GetMod(), node.GetId())
				}
				shown[tree.GetMod()] = append(shown[tree.GetMod()], described)
			}
		}
		described["interface"] = shown
	}
	return mcp.JSON(described)
}

// describeNode returns a node's fields without its styles, with its kind by
// name, such as button.
func describeNode(node *ui.Node) (map[string]any, error) {
	plain := node.CloneVT()
	plain.Style, plain.Hover = nil, nil
	data, err := plain.MarshalJSON()
	if err != nil {
		return nil, err
	}
	var fields map[string]any
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	fields["kind"] = strings.ToLower(strings.TrimPrefix(node.GetKind().String(), "KIND_"))
	return fields, nil
}
