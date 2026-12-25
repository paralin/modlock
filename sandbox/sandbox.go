package sandbox

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/paralin/modlock/sandbox/hostcall"
	"github.com/paralin/modlock/sandbox/roster"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm"
	"github.com/paralin/modlock/src/wasm/ui"
	"github.com/pkg/errors"
	"github.com/tetratelabs/wazero"
)

// frameInterval is the sandbox's frame clock.
const frameInterval = time.Second / 60

// Sandbox runs mods without a game, as a server would with a stand-in
// player and the bots a mod adds: it starts each mod, gives it the world
// and the frame clock, passes the player's commands and button presses to
// it, and reports its logs, the messages it shows the player and its
// interface as host events. Host calls that need the game answer empty,
// except the roster, the stand-in pawn, the map's entities, and the
// entities and objects a mod creates.
type Sandbox struct {
	// config describes the session.
	config Config
	// cache keeps compiled modules, so a reload and the interpreters compile
	// once, and once across sessions when the config names a directory.
	cache wazero.CompilationCache
	// actions carries work for the session's goroutine, which owns the fields
	// below.
	actions chan func(context.Context)
	// stop ends the session.
	stop context.CancelFunc
	// done is closed when the session ends.
	done chan struct{}

	// host answers the mods' host calls.
	host *host
	// mods are the running mods, in load order.
	mods []*running
	// interpreters is the interpreters' directory once found.
	interpreters string
	// tick counts frames.
	tick uint64
}

// running is one mod in the session.
type running struct {
	// guest is the instance as the host knows it.
	guest *guest
	// mod is the running instance, or nil after it failed.
	mod *Mod
	// wants lists the events the mod consumes.
	wants *wasm.StartResult
	// heard is what the instance has heard of the roster.
	heard roster.Listener
}

// Start starts the mods in a new sandbox. A mod that fails to load reports
// the failure and leaves the others running.
func Start(ctx context.Context, config Config) *Sandbox {
	ctx, stop := context.WithCancel(ctx)
	s := &Sandbox{
		config:  config,
		cache:   compilationCache(config.Compiled),
		actions: make(chan func(context.Context)),
		stop:    stop,
		done:    make(chan struct{}),
	}
	go s.run(ctx)
	return s
}

// compilationCache returns a cache that keeps compiled modules in dir, or in
// memory when dir is empty or cannot hold them; a missing cache only costs
// compile time.
func compilationCache(dir string) wazero.CompilationCache {
	if dir != "" {
		if cache, err := wazero.NewCompilationCacheWithDir(dir); err == nil {
			return cache
		}
	}
	return wazero.NewCompilationCache()
}

// Reload replaces the running mod with the build at path, or reports why it
// did not load and keeps the running one. It returns once the build loaded or
// failed to.
func (s *Sandbox) Reload(ctx context.Context, path string) error {
	return s.do(ctx, func(ctx context.Context) {
		s.load(ctx, path)
	})
}

// Command passes line to the mods as the player's command, as if typed in
// chat, and reports whether a mod claimed it. A leading slash is optional.
func (s *Sandbox) Command(ctx context.Context, line string) (bool, error) {
	var handled bool
	err := s.do(ctx, func(ctx context.Context) {
		handled = s.command(ctx, line)
	})
	return handled, err
}

// Press presses the button node in the interface mod shows the player in
// slot, or with an action sends the press node's layout script made with
// that payload, and reports whether the mod is running to receive it. It
// refuses an action or payload the game's host would not pass on.
func (s *Sandbox) Press(ctx context.Context, mod string, slot int32, node, action, payload string) (bool, error) {
	// Hold a layout's press to what the game carries.
	if action != "" && !layoutAction.MatchString(action) {
		return false, errors.Errorf("%s cannot name a layout's press", action)
	}
	if len(payload) > maxActionPayload || !utf8.ValidString(payload) || (action == "" && payload != "") {
		return false, errors.New("a layout's press carries at most 180 bytes of text")
	}

	// Deliver the press to the mod that shows it.
	return s.send(ctx, mod, "UiPress", &ui.UiPressEvent{Player: slot, Node: node, Action: action, Payload: payload})
}

// layoutAction matches the name of a layout's press, as the game's host
// takes it.
var layoutAction = regexp.MustCompile(`^[\w.-]{1,64}$`)

// maxActionPayload is the most bytes of text a layout's press carries.
const maxActionPayload = 180

// Input delivers a change to an input in the interface mod shows the
// event's player, and reports whether the mod is running to receive it. The
// creator's own preview sends it, so the sandbox passes the value on as sent.
func (s *Sandbox) Input(ctx context.Context, mod string, event *ui.UiInputEvent) (bool, error) {
	return s.send(ctx, mod, "UiInput", event)
}

// Window delivers the run of a list's rows the preview's renderer asks mod
// to show the event's player, as the game's host does, and reports whether
// the mod is running to receive it. The mod keeps the rows and answers by
// drawing the window.
func (s *Sandbox) Window(ctx context.Context, mod string, event *ui.UiWindowEvent) (bool, error) {
	return s.send(ctx, mod, "UiWindow", event)
}

// send delivers one event to the mod named slug and reports whether the mod
// is running and handled it.
func (s *Sandbox) send(ctx context.Context, slug, method string, event hostcall.Message) (bool, error) {
	var handled bool
	err := s.do(ctx, func(ctx context.Context) {
		if mod := s.find(slug); mod != nil {
			handled = s.deliver(ctx, mod, method, event, nil)
		}
	})
	return handled, err
}

// find returns the mod named slug, running or stopped, or nil.
func (s *Sandbox) find(slug string) *running {
	for _, mod := range s.mods {
		if mod.guest.slug() == slug {
			return mod
		}
	}
	return nil
}

// Call calls one method of a service a running mod serves and reports the
// answer as a called event, as the host does.
func (s *Sandbox) Call(ctx context.Context, call *control.ModCall) error {
	return s.do(ctx, func(ctx context.Context) {
		// Find the mod; one that stopped waits for its next build.
		result := &control.ModCallResult{Id: call.GetId(), Mod: call.GetMod()}
		defer func() { s.host.report(&control.HostEvent{Body: &control.HostEvent_Called{Called: result}}) }()
		mod := s.find(call.GetMod())
		if mod == nil || mod.mod == nil {
			result.Error = "no running mod is named " + call.GetMod()
			return
		}

		// Call the service. A mod that trapped also reports its failure, and
		// the other mods hear of the bots the call added or a trap removed.
		defer s.announceAll(ctx)
		request := &wasm.ServiceCall{Service: call.GetService(), Method: call.GetMethod(), Payload: call.GetPayload()}
		reply := &wasm.ServiceReply{}
		if err := s.attempt(ctx, mod, "Serve", request, reply); err != nil {
			result.Error = err.Error()
			if mod.mod == nil {
				s.host.failed(call.GetMod(), err)
			}
			return
		}
		result.Payload = reply.GetPayload()
	})
}

// Wait waits for the session to end.
func (s *Sandbox) Wait() error {
	<-s.done
	return nil
}

// Stop ends the session.
func (s *Sandbox) Stop() {
	s.stop()
}

// run owns the mods: it starts them, then runs actions and frames until ctx
// ends.
func (s *Sandbox) run(ctx context.Context) {
	// Stop the mods and mark the session ended on return.
	defer close(s.done)
	defer s.close()

	// Start the host and its mods, then the player joins.
	s.host = newHost(s.config)
	s.host.report(&control.HostEvent{Body: &control.HostEvent_Ready{Ready: &control.ServerReady{Map: s.config.Map}}})
	for _, path := range s.config.Mods {
		s.load(ctx, path)
	}
	s.host.report(&control.HostEvent{Body: &control.HostEvent_Joined{Joined: &control.PlayerJoined{
		Slot:    player.GetPlayer(),
		Name:    player.GetName(),
		SteamId: player.GetSteamId(),
	}}})

	// Handle the session's requests and frames until it ends. The frame
	// clock is the server's tick, not a wait on state.
	//gostyle:timer deadline
	clock := time.NewTicker(frameInterval)
	defer clock.Stop()
	started := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case action := <-s.actions:
			action(ctx)
		case now := <-clock.C:
			s.frame(ctx, now.Sub(started))
		}
	}
}

// load starts the built mod at path, or reports why it did not start. A
// session that is ending reports nothing.
func (s *Sandbox) load(ctx context.Context, path string) {
	slug := filepath.Base(path)
	build, err := ReadBuild(os.DirFS(path))
	if err == nil {
		slug = build.Manifest.GetSlug()
		err = s.replace(ctx, path, build)
	}
	if err != nil && ctx.Err() == nil {
		s.host.failed(slug, err)
	}
}

// replace starts the build at path and puts it in the place of the running mod
// of the same name, or adds it. A build that fails to start leaves the running
// mod as it was.
func (s *Sandbox) replace(ctx context.Context, path string, build *Build) error {
	// Admit the instance; a needed service without a provider refuses it.
	guest, err := newGuest(s.host, path, build)
	if err != nil {
		return err
	}

	// Clear the running instance's bots and entities before the new one
	// starts, so it can take the same slots and finds only its own entities.
	slug := guest.slug()
	cleared := s.host.clear(slug)
	started, err := s.start(ctx, guest, build)
	if err != nil {
		s.host.clear(slug)
		s.host.restore(cleared)
		return err
	}

	// Replace the running mod; its started service calls end with it. The
	// other mods then hear of the bots the new instance added.
	old := s.find(slug)
	if old == nil {
		s.mods = append(s.mods, started)
	} else {
		if old.mod != nil {
			_ = old.mod.Close(ctx)
		}
		*old = *started
	}
	s.host.report(&control.HostEvent{Body: &control.HostEvent_Started{Started: &control.ModStarted{Mod: slug, Reloaded: old != nil}}})
	s.announceAll(ctx)
	return nil
}

// start loads build's module, starts it and gives it the world. What an
// instance placed before it failed is the caller's to clear.
func (s *Sandbox) start(ctx context.Context, guest *guest, build *Build) (*running, error) {
	// Load the mod's own module, or the interpreter for its source.
	module, source, err := s.module(ctx, build)
	if err != nil {
		return nil, err
	}
	mod, err := Load(ctx, module, Options{Calls: guest.answer, Output: &lines{write: guest.log}, Cache: s.cache})
	if err != nil {
		return nil, err
	}

	// Start it, report the roster as a game server does before the next
	// event, then give it the world and report the roster again. Bots added
	// during Start or World are announced after each returns, so join events
	// are not nested in a host call. A build from before the report answers
	// that it has no such method and keeps asking for its players.
	run := &running{guest: guest, mod: mod, wants: &wasm.StartResult{}}
	err = mod.Deliver(ctx, "Start", &wasm.StartEvent{Args: s.config.Args, Source: source}, run.wants)
	if err == nil {
		err = s.announceTo(ctx, run)
	}
	if err == nil && s.config.Map != "" {
		err = mod.Deliver(ctx, "World", &wasm.WorldEvent{Map: s.config.Map}, nil)
		if err == nil {
			err = s.announceTo(ctx, run)
		}
	}
	if err != nil {
		_ = mod.Close(ctx)
		return nil, err
	}
	return run, nil
}

// module returns the module that runs build and the source it evaluates,
// which is empty for a WebAssembly mod.
func (s *Sandbox) module(ctx context.Context, build *Build) ([]byte, []byte, error) {
	// A WebAssembly mod is its own module.
	runtime := build.Manifest.GetRuntime()
	if runtime == wasm.Manifest_RUNTIME_WASM {
		return build.Entry, nil, nil
	}

	// Read the interpreter for the mod's source.
	file := Interpreter(runtime)
	if file == "" {
		return nil, nil, errors.Errorf("mod.json names the runtime %s, which this Modlock does not run", runtime)
	}
	if s.interpreters == "" {
		dir, err := s.config.Interpreters(ctx)
		if err != nil {
			return nil, nil, errors.Wrap(err, "find the interpreters")
		}
		s.interpreters = dir
	}
	module, err := os.ReadFile(filepath.Join(s.interpreters, file))
	if err != nil {
		return nil, nil, errors.Wrap(err, "read the interpreter")
	}
	return module, build.Entry, nil
}

// command passes line to each mod in order until one claims it, and reports
// whether one did.
func (s *Sandbox) command(ctx context.Context, line string) bool {
	line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "/"))
	if line == "" {
		return false
	}
	for _, mod := range s.mods {
		claimed := &wasm.CommandResult{}
		event := &wasm.CommandEvent{Player: player.GetPlayer(), Line: line}
		if s.deliver(ctx, mod, "Command", event, claimed) && claimed.GetClaimed() {
			return true
		}
	}
	return false
}

// frame ends each mod's started service calls, then gives one frame to each
// mod that consumes frames.
func (s *Sandbox) frame(ctx context.Context, elapsed time.Duration) {
	s.tick++
	for _, mod := range s.mods {
		mod.guest.endServiceCalls(func(end *wasm.ServiceRepliedEvent) bool {
			return s.deliver(ctx, mod, "ServiceReplied", end, nil)
		})
		if mod.wants.GetFrames() {
			s.deliver(ctx, mod, "Frame", s.frameEvent(elapsed), nil)
		}
	}
}

// frameEvent is the Frame at the current tick, elapsed after the session began.
func (s *Sandbox) frameEvent(elapsed time.Duration) *wasm.FrameEvent {
	return &wasm.FrameEvent{Tick: s.tick, TimeSeconds: elapsed.Seconds(), Movement: s.host.roster.Movement()}
}

// announceTo tells one running instance about a roster it has not seen. It
// runs between events, never inside a host call. It returns an error only when
// the instance stopped on a report.
func (s *Sandbox) announceTo(ctx context.Context, run *running) error {
	if run.mod == nil {
		return nil
	}
	var stopped error
	s.host.roster.Report(&run.heard, run.wants.GetJoins(), func(method string, event hostcall.Message) {
		if run.mod == nil {
			return
		}
		if err := s.attempt(ctx, run, method, event, nil); run.mod == nil {
			stopped = err
		}
	})
	return stopped
}

// announceAll tells every running mod about a roster it has not seen. When one
// stops on a report, it starts over, since that mod's bots left.
func (s *Sandbox) announceAll(ctx context.Context) {
	for _, run := range s.mods {
		if err := s.announceTo(ctx, run); err != nil {
			s.host.failed(run.guest.slug(), err)
			s.announceAll(ctx)
			return
		}
	}
}

// deliver passes one event to a running mod and reports whether it handled
// the event, reporting a failure as the host does.
func (s *Sandbox) deliver(ctx context.Context, mod *running, method string, request, response hostcall.Message) bool {
	// Skip a mod that stopped.
	if mod.mod == nil {
		return false
	}

	// Deliver the event; a session that is ending reports nothing.
	err := s.attempt(ctx, mod, method, request, response)
	if err == nil {
		s.announceAll(ctx)
		return true
	}
	if ctx.Err() == nil {
		s.host.failed(mod.guest.slug(), err)
		s.announceAll(ctx)
	}
	return false
}

// attempt passes one event to a running mod and returns the mod's error. A
// slow event is logged, as the host warns of it. A mod that traps or runs out
// of time stops, its bots and entities leave with it, and it waits for its next
// build, as the host's waits for a player's restart.
func (s *Sandbox) attempt(ctx context.Context, mod *running, method string, request, response hostcall.Message) error {
	// Deliver the event and log a slow one.
	began := time.Now()
	err := mod.mod.Deliver(ctx, method, request, response)
	if took := time.Since(began); took >= slowEvent {
		mod.guest.log("slow: " + method + " took " + strconv.FormatInt(took.Milliseconds(), 10) + " ms")
	}

	// An error from a closed instance stops the mod.
	if err != nil && ctx.Err() == nil && mod.mod.Stopped() {
		_ = mod.mod.Close(ctx)
		mod.mod = nil
		s.host.clear(mod.guest.slug())
	}
	return err
}

// close reports the player's metrics as the mods stop, as a server does when
// the player leaves, then stops every mod, removes the records that last only
// the session and frees the compiled modules.
func (s *Sandbox) close() {
	// Report the metrics while every mod is still loaded.
	for _, mod := range s.mods {
		s.host.reportMetrics(mod.guest.slug())
	}

	// Stop the mods, then free what the session kept for them.
	ctx := context.Background()
	for _, mod := range s.mods {
		if mod.mod != nil {
			_ = mod.mod.Close(ctx)
		}
	}
	s.host.records.close(s.host.log)
	_ = s.cache.Close(ctx)
}

// do runs action on the session's goroutine and returns once it finished,
// unless ctx or the session ends first.
func (s *Sandbox) do(ctx context.Context, action func(context.Context)) error {
	done := make(chan struct{})
	run := func(ctx context.Context) {
		defer close(done)
		action(ctx)
	}
	select {
	case s.actions <- run:
		<-done
		return nil
	case <-s.done:
		return errors.New("the sandbox stopped")
	case <-ctx.Done():
		return context.Canceled
	}
}
