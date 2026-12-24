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

	"github.com/paralin/modlock/boards"
	"github.com/paralin/modlock/files"
	"github.com/paralin/modlock/metrics"
	"github.com/paralin/modlock/settings"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm"
	"github.com/paralin/modlock/src/wasm/effects"
	metricspb "github.com/paralin/modlock/src/wasm/metrics"
	"github.com/paralin/modlock/src/wasm/players"
	settingspb "github.com/paralin/modlock/src/wasm/settings"
	"github.com/paralin/modlock/src/wasm/ui"
	"github.com/pkg/errors"
	"github.com/tetratelabs/wazero"
)

// frameInterval is the sandbox's frame clock.
const frameInterval = time.Second / 60

// player is the stand-in player every sandbox holds. It develops and tests
// the mod, as the local players of a play session do.
var player = &players.Connection{
	Player:     0,
	SteamId:    76561197960265728,
	Name:       "Player",
	Ready:      true,
	Generation: 1,
	Roles:      []players.ModRole{players.ModRole_MOD_ROLE_DEVELOPER, players.ModRole_MOD_ROLE_TESTER},
}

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
	// actions carries work for the session's goroutine, which owns the mods.
	actions chan func(context.Context)
	// stop ends the session.
	stop context.CancelFunc
	// done is closed when the session ends.
	done chan struct{}
	// mods are the running mods, in load order.
	mods []*running
	// interpreters is the interpreters' directory once found.
	interpreters string
	// tick counts frames.
	tick uint64
	// settings keeps the player's settings.
	settings *settings.File
	// tallies holds the stand-in player's metric totals by mod, which the
	// session logs when it ends.
	tallies map[string]*metrics.Tally
	// handoff holds the handoff state of each mod for the game and for the
	// stand-in player, which the next build reads back after a reload.
	handoff map[handoffKey]string
	// roster is the session's players: the stand-in human and every bot a
	// mod has added.
	roster *roster
	// entities are the session's entities: the map's, loaded from
	// maps/<map>.vpk or data/sandbox-entities.json, then any a mod creates.
	entities *entityIndex
	// worlds holds what each mod placed in the world, by slug: the entities
	// it created and its models, particles, text and fog.
	worlds map[string]*modWorld
	// binder vouches for the connections the scores service binds.
	binder boards.Binder
	// boards ranks each mod's scores for the session, by slug.
	boards map[string]*boards.Local
}

// handoffLimit is the most handoff state a mod sets in one call, as a server
// allows.
const handoffLimit = 64 * 1024

// handoffKey names one mod's handoff state: the game's, or the player's.
type handoffKey struct {
	// mod is the mod's slug.
	mod string
	// player is set for the stand-in player's state.
	player bool
}

// running is one mod in the session.
type running struct {
	// name is the mod's slug, which a reload matches.
	name string
	// mod is the running instance, or nil after it failed.
	mod *Mod
	// wants lists the events the mod consumes.
	wants *wasm.StartResult
	// calls holds the instance's started service calls until a frame ends
	// them.
	calls *serviceCalls
	// heard is the player in each slot as the instance last heard of them in
	// PlayerJoined, so it hears each join and leave once.
	heard [maxPlayerSlots]*players.Connection
	// seen is the roster revision the instance last heard of.
	seen uint64
}

// Start starts the mods in a new sandbox. A mod that fails to load reports
// the failure and leaves the others running.
func Start(ctx context.Context, config Config) *Sandbox {
	// Make the session and run it on its own goroutine.
	ctx, stop := context.WithCancel(ctx)
	s := newSandbox(config)
	s.cache = compilationCache(config.Compiled)
	s.actions = make(chan func(context.Context))
	s.stop = stop
	s.done = make(chan struct{})
	go s.run(ctx)
	return s
}

// newSandbox returns a session holding only the stand-in player, with no map
// entities and no mods.
func newSandbox(config Config) *Sandbox {
	return &Sandbox{
		config:   config,
		tallies:  map[string]*metrics.Tally{},
		roster:   newRoster(),
		entities: newEntityIndex(),
		binder:   boards.Binder{Seat: standIn},
	}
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
	var pressed bool
	event := &ui.UiPressEvent{Player: slot, Node: node, Action: action, Payload: payload}
	err := s.do(ctx, func(ctx context.Context) {
		for _, running := range s.mods {
			if running.name == mod {
				pressed = s.deliver(ctx, running, "UiPress", event, nil)
			}
		}
	})
	return pressed, err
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
	var changed bool
	err := s.do(ctx, func(ctx context.Context) {
		for _, running := range s.mods {
			if running.name == mod {
				changed = s.deliver(ctx, running, "UiInput", event, nil)
			}
		}
	})
	return changed, err
}

// Window delivers the run of a list's rows the preview's renderer asks mod
// to show the event's player, as the game's host does, and reports whether
// the mod is running to receive it. The mod keeps the rows and answers by
// drawing the window.
func (s *Sandbox) Window(ctx context.Context, mod string, event *ui.UiWindowEvent) (bool, error) {
	var asked bool
	err := s.do(ctx, func(ctx context.Context) {
		for _, running := range s.mods {
			if running.name == mod {
				asked = s.deliver(ctx, running, "UiWindow", event, nil)
			}
		}
	})
	return asked, err
}

// Call calls one method of a service a running mod serves and reports the
// answer as a called event, as the host does.
func (s *Sandbox) Call(ctx context.Context, call *control.ModCall) error {
	return s.do(ctx, func(ctx context.Context) {
		// Find the mod; one that stopped waits for its next build.
		result := &control.ModCallResult{Id: call.GetId(), Mod: call.GetMod()}
		defer func() { s.event(&control.HostEvent{Body: &control.HostEvent_Called{Called: result}}) }()
		var mod *running
		for _, candidate := range s.mods {
			if candidate.name == call.GetMod() && candidate.mod != nil {
				mod = candidate
			}
		}
		if mod == nil {
			result.Error = "no running mod is named " + call.GetMod()
			return
		}

		// Call the service. A mod that trapped also reports its failure.
		request := &wasm.ServiceCall{Service: call.GetService(), Method: call.GetMethod(), Payload: call.GetPayload()}
		reply := &wasm.ServiceReply{}
		if err := s.attempt(ctx, mod, "Serve", request, reply); err != nil {
			result.Error = err.Error()
			if mod.mod == nil {
				s.failed(mod.name, err)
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

	// Read the player's settings; a file that does not read starts empty.
	var err error
	if s.settings, err = settings.Open(s.config.Settings); err != nil {
		s.log("", "settings: "+err.Error()+"; starting without them")
	}

	// Load the map's entities before the mods start, then start the world
	// and its mods, then the player joins.
	s.loadMapEntities()
	s.event(&control.HostEvent{Body: &control.HostEvent_Ready{Ready: &control.ServerReady{Map: s.config.Map}}})
	for _, path := range s.config.Mods {
		s.load(ctx, path)
	}
	s.event(&control.HostEvent{Body: &control.HostEvent_Joined{Joined: &control.PlayerJoined{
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

// load starts the built mod at path, replacing the running mod of the same
// name once the new one starts.
func (s *Sandbox) load(ctx context.Context, path string) {
	// Read the build; a failure leaves the running mod as it is.
	name := filepath.Base(path)
	build, err := ReadBuild(os.DirFS(path))
	if err == nil {
		name = build.Manifest.GetSlug()
	}
	fail := func(err error) {
		if ctx.Err() != nil {
			return
		}
		s.event(&control.HostEvent{Body: &control.HostEvent_Failed{Failed: &control.ModFailed{
			Mod:   name,
			Error: err.Error(),
		}}})
	}
	if err != nil {
		fail(err)
		return
	}

	// Name the provider of each service it calls; a needed one missing
	// refuses the mod before it starts.
	if err := s.provide(path, build); err != nil {
		fail(err)
		return
	}

	// Drop this mod's earlier bots and world before the new instance
	// starts, as the host clears an unloading mod, so it can take the same
	// slots and finds only its own entities. Restore them if the new build
	// fails, and keep the running instance as it is.
	snapshot := s.roster.take(name)
	world := s.takeWorld(name)

	// Load its module and start it in the world.
	run, err := s.start(ctx, name, build)
	if err != nil {
		s.restoreWorld(name, world)
		s.roster.restore(snapshot)
		fail(err)
		return
	}

	// Replace the running mod of the same name, or add it; the calls the
	// old instance started end with it. The other mods then hear of the
	// bots it added.
	reloaded := false
	for i, old := range s.mods {
		if old.name == name {
			if old.mod != nil {
				_ = old.mod.Close(ctx)
			}
			s.mods[i], reloaded = run, true
		}
	}
	if !reloaded {
		s.mods = append(s.mods, run)
	}
	s.event(&control.HostEvent{Body: &control.HostEvent_Started{Started: &control.ModStarted{Mod: name, Reloaded: reloaded}}})
	s.announceAll(ctx)
}

// start loads build's module, starts it and gives it the world. A failure
// takes back the bots the instance added and what it placed in the world.
func (s *Sandbox) start(ctx context.Context, name string, build *Build) (*running, error) {
	// Choose the module: the mod's own, or the interpreter for its source.
	module, source, err := s.module(ctx, build)
	if err != nil {
		return nil, err
	}

	// Load it with the sandbox answering its host calls.
	run := &running{name: name, calls: &serviceCalls{}, wants: &wasm.StartResult{}}
	run.mod, err = Load(ctx, module, Options{
		Calls:  func(call *wasm.Call) *wasm.Reply { return s.answer(build, run.calls, call) },
		Output: &lines{write: func(line string) { s.log(name, line) }},
		Cache:  s.cache,
	})
	if err != nil {
		return nil, err
	}

	// Start it, report the roster as a game server does before the next
	// event, then give it the world and report the roster again. Bots added
	// during Start or World are announced after each returns, so join events
	// are not nested in a host call. A build from before the report answers
	// that it has no such method and keeps asking for its players.
	err = run.mod.Deliver(ctx, "Start", &wasm.StartEvent{Args: s.config.Args, Source: source}, run.wants)
	if err == nil {
		s.announceTo(ctx, run)
	}
	if err == nil && s.config.Map != "" {
		err = run.mod.Deliver(ctx, "World", &wasm.WorldEvent{Map: s.config.Map}, nil)
		if err == nil {
			s.announceTo(ctx, run)
		}
	}
	if err != nil {
		s.roster.take(name)
		s.takeWorld(name)
		_ = run.mod.Close(ctx)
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
		s.endCalls(ctx, mod)
		if mod.wants.GetFrames() {
			s.deliver(ctx, mod, "Frame", s.frameEvent(elapsed.Seconds()), nil)
		}
	}
}

// deliver passes one event to a running mod and reports whether it handled
// the event, reporting a failure as the host does.
func (s *Sandbox) deliver(ctx context.Context, mod *running, method string, request, response message) bool {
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
		if mod.mod == nil {
			s.roster.take(mod.name)
		}
		s.failed(mod.name, err)
		s.announceAll(ctx)
	}
	return false
}

// attempt passes one event to a running mod and returns the mod's error. A
// slow event is logged, as the host warns of it. A mod that traps or runs out
// of time stops and waits for its next build, as the host's waits for a
// player's restart.
func (s *Sandbox) attempt(ctx context.Context, mod *running, method string, request, response message) error {
	// Deliver the event and log a slow one.
	began := time.Now()
	err := mod.mod.Deliver(ctx, method, request, response)
	if took := time.Since(began); took >= slowEvent {
		s.log(mod.name, "slow: "+method+" took "+strconv.FormatInt(took.Milliseconds(), 10)+" ms")
	}

	// An error from a closed instance stops the mod.
	if err != nil && ctx.Err() == nil && mod.mod.Stopped() {
		_ = mod.mod.Close(ctx)
		mod.mod = nil
	}
	return err
}

// failed reports that mod failed with err.
func (s *Sandbox) failed(mod string, err error) {
	s.event(&control.HostEvent{Body: &control.HostEvent_Failed{Failed: &control.ModFailed{Mod: mod, Error: err.Error()}}})
}

// answer answers a host call from the mod manifest describes. It reports
// what the player would see or what the server log would show, names the
// stand-in player, keeps the player's settings, refuses service calls as a
// host without extensions does, and answers the rest empty, as for a player
// without a hero.
func (s *Sandbox) answer(build *Build, calls *serviceCalls, call *wasm.Call) *wasm.Reply {
	// Decode the requests the sandbox reports.
	manifest := build.Manifest
	mod := manifest.GetSlug()
	switch call.GetMethod() {
	case "Log":
		request := &wasm.LogRequest{}
		if request.UnmarshalVT(call.GetRequest()) == nil {
			s.log(mod, request.GetMessage())
		}
	case "Chat":
		request := &effects.ChatRequest{}
		if request.UnmarshalVT(call.GetRequest()) == nil {
			s.message(mod, request.GetPlayer(), control.MessageKind_MESSAGE_KIND_CHAT, "", request.GetText())
		}
	case "CenterText":
		request := &effects.CenterTextRequest{}
		if request.UnmarshalVT(call.GetRequest()) == nil {
			s.message(mod, request.GetPlayer(), control.MessageKind_MESSAGE_KIND_CENTER, "", request.GetText())
		}
	case "Announce":
		request := &effects.AnnounceRequest{}
		if request.UnmarshalVT(call.GetRequest()) == nil {
			s.message(mod, request.GetPlayer(), control.MessageKind_MESSAGE_KIND_ANNOUNCEMENT, request.GetTitle(), request.GetText())
		}
	case "ServerCommand":
		request := &wasm.ServerCommandRequest{}
		if request.UnmarshalVT(call.GetRequest()) == nil {
			s.log(mod, "server command: "+request.GetCommand())
		}
	case "Ui":
		request := &ui.UiRequest{}
		if request.UnmarshalVT(call.GetRequest()) == nil {
			s.event(&control.HostEvent{Body: &control.HostEvent_Ui{Ui: &control.UiChanged{
				Mod:    mod,
				Slot:   request.GetPlayer(),
				Change: request.GetChange(),
			}}})
		}
	case "Players":
		response, _ := (&players.PlayersResponse{Players: s.roster.connections()}).MarshalVT()
		return &wasm.Reply{Response: response}
	case "AddBot", "RemoveBot", "Pawn", "Pawns", "SelectHero", "ChangeTeam", "Spectate", "Kill", "Respawn":
		return s.answerPlayerCall(mod, call)
	case "Teleport", "MovePlayer", "WatchMovement":
		return s.answerWorldCall(call)
	case "FindEntities", "FindEntitiesByName", "EntityPosition", "EntityName", "EntityClass", "ReadField",
		"ReadFieldList", "WriteField", "WriteFieldList", "CreateEntity", "SpawnNpc", "CreatePickup", "PickupPresent",
		"MoveEntity", "MoveNpc", "RemoveEntity", "RemoveNpc", "RemovePickup", "SetEntityHidden", "ShowEntityOnlyTo",
		"ShowEntityToAll", "FireInput":
		return s.answerEntityCall(build, call)
	case "CreateModel", "CreateText", "CreateParticle", "CreateFog", "MoveObject", "SetText", "SetObjectHidden",
		"ShowObjectOnlyTo", "ShowObjectToAll", "RemoveObject", "ObjectEntity":
		return s.answerObjectCall(build, call)
	case "PlayerSetting":
		request := &settingspb.PlayerSettingRequest{}
		if request.UnmarshalVT(call.GetRequest()) == nil {
			response, _ := (&settingspb.SettingResponse{Value: s.setting(manifest, request.GetPlayer(), request.GetKey())}).MarshalVT()
			return &wasm.Reply{Response: response}
		}
	case "SetPlayerSetting":
		request := &settingspb.SetPlayerSettingRequest{}
		if request.UnmarshalVT(call.GetRequest()) == nil {
			s.setSetting(manifest, request.GetPlayer(), request.GetKey(), request.GetValue())
		}
	case "AddMetric":
		request := &metricspb.AddMetricRequest{}
		if request.UnmarshalVT(call.GetRequest()) == nil {
			s.addMetric(manifest, request)
		}
	case "Handoff", "HandedOff", "PlayerHandoff", "PlayerHandedOff":
		return s.handOff(mod, call)
	case "ReadFile", "ReadFileBytes", "WriteFile":
		return s.file(build, call)
	case "CallService":
		request := &wasm.ServiceCall{}
		_ = request.UnmarshalVT(call.GetRequest())
		if reply := s.callService(build, request); reply != nil {
			return reply
		}
		return &wasm.Reply{Error: "this host provides no service " + request.GetService()}
	case "StartServiceCall":
		return s.startServiceCall(build, calls, call)
	}

	return &wasm.Reply{}
}

// handOff answers a call that sets or reads the handoff state of mod for the
// game or the stand-in player. A bot's slot has none.
func (s *Sandbox) handOff(mod string, call *wasm.Call) *wasm.Reply {
	// Find the state the call names.
	key := handoffKey{mod: mod}
	var slot int32
	var text string
	sets := true
	switch call.GetMethod() {
	case "Handoff":
		request := &wasm.HandoffRequest{}
		if err := request.UnmarshalVT(call.GetRequest()); err != nil {
			return &wasm.Reply{Error: "the Handoff request is malformed"}
		}
		text, slot = request.GetText(), player.GetPlayer()
	case "PlayerHandoff":
		request := &wasm.HandoffPlayerRequest{}
		if err := request.UnmarshalVT(call.GetRequest()); err != nil {
			return &wasm.Reply{Error: "the PlayerHandoff request is malformed"}
		}
		key.player, text, slot = true, request.GetText(), request.GetPlayer()
	case "HandedOff":
		sets, slot = false, player.GetPlayer()
	case "PlayerHandedOff":
		request := &players.PlayerRequest{}
		if err := request.UnmarshalVT(call.GetRequest()); err != nil {
			return &wasm.Reply{Error: "the PlayerHandedOff request is malformed"}
		}
		key.player, sets, slot = true, false, request.GetPlayer()
	}

	// Set or read it, as a server does for one player.
	if sets {
		if len(text) > handoffLimit {
			return &wasm.Reply{Error: "handoff state is limited to 64 KiB"}
		}
		if slot != player.GetPlayer() {
			return &wasm.Reply{}
		}
		if s.handoff == nil {
			s.handoff = map[handoffKey]string{}
		}
		if text == "" {
			delete(s.handoff, key)
		} else {
			s.handoff[key] = text
		}
		return &wasm.Reply{}
	}
	response := &wasm.HandedOffResponse{}
	if slot == player.GetPlayer() {
		response.Text = s.handoff[key]
	}
	data, _ := response.MarshalVT()
	return &wasm.Reply{Response: data}
}

// file answers a call that reads or writes one of build's files, kept in a
// directory named by its slug.
func (s *Sandbox) file(build *Build, call *wasm.Call) *wasm.Reply {
	// Find the mod's files.
	mod := &files.Mod{Data: build.Data}
	if s.config.Files != "" {
		mod.Written = filepath.Join(s.config.Files, build.Manifest.GetSlug())
	}

	// Write the file, or read it and leave its contents unset when it is missing.
	if call.GetMethod() == "WriteFile" {
		request := &wasm.WriteFileRequest{}
		if err := request.UnmarshalVT(call.GetRequest()); err != nil {
			return &wasm.Reply{Error: "the WriteFile request is malformed"}
		}
		if err := mod.Write(request.GetPath(), request.GetText()); err != nil {
			return &wasm.Reply{Error: err.Error()}
		}
		return &wasm.Reply{}
	}
	request := &wasm.ReadFileRequest{}
	if err := request.UnmarshalVT(call.GetRequest()); err != nil {
		return &wasm.Reply{Error: "the ReadFile request is malformed"}
	}
	text, found, err := mod.Read(request.GetPath())
	if err != nil {
		return &wasm.Reply{Error: err.Error()}
	}
	var data []byte
	if call.GetMethod() == "ReadFileBytes" {
		response := &wasm.ReadFileBytesResponse{}
		if found {
			response.Data = []byte(text)
		}
		data, _ = response.MarshalVT()
	} else {
		response := &wasm.ReadFileResponse{}
		if found {
			response.Text = &text
		}
		data, _ = response.MarshalVT()
	}
	return &wasm.Reply{Response: data}
}

// message reports a message mod showed the player in slot.
func (s *Sandbox) message(mod string, slot int32, kind control.MessageKind, title, text string) {
	s.event(&control.HostEvent{Body: &control.HostEvent_Message{Message: &control.PlayerMessage{
		Mod:   mod,
		Slot:  slot,
		Kind:  kind,
		Title: title,
		Text:  text,
	}}})
}

// setting returns the player's value of a setting manifest declares: the
// kept value while the setting accepts it, or its default. An undeclared
// setting reads empty.
func (s *Sandbox) setting(manifest *wasm.Manifest, slot int32, key string) string {
	declared := settings.Find(manifest, key)
	if declared == nil {
		return ""
	}
	if slot == player.GetPlayer() {
		if kept, ok := s.settings.Value(manifest.GetSlug(), player.GetSteamId(), key); ok {
			if value, ok := settings.Canonical(declared, kept); ok {
				return value
			}
		}
	}
	return settings.Default(declared)
}

// setSetting keeps the player's new value of a setting manifest declares,
// logging a value the setting refuses.
func (s *Sandbox) setSetting(manifest *wasm.Manifest, slot int32, key, value string) {
	// Accept only a value of a declared setting.
	mod := manifest.GetSlug()
	declared := settings.Find(manifest, key)
	if declared == nil {
		s.log(mod, "mod.json declares no setting "+key)
		return
	}
	canonical, ok := settings.Canonical(declared, value)
	if !ok {
		s.log(mod, value+" is not a value of "+declared.GetLabel())
		return
	}

	// Keep it for the stand-in player; another slot is a bot's.
	if slot != player.GetPlayer() {
		return
	}
	if err := s.settings.Store(mod, player.GetSteamId(), key, canonical); err != nil {
		s.log(mod, "settings: "+err.Error())
	}
}

// addMetric adds to the stand-in player's total of a metric manifest
// declares, logging a call the declaration refuses.
func (s *Sandbox) addMetric(manifest *wasm.Manifest, request *metricspb.AddMetricRequest) {
	// Count only a declared metric and label.
	mod := manifest.GetSlug()
	declared := metrics.Find(manifest, request.GetName())
	if declared == nil {
		s.log(mod, "mod.json declares no metric "+request.GetName())
		return
	}
	if !metrics.Labeled(declared, request.GetLabel()) {
		s.log(mod, request.GetLabel()+" is not a label of metric "+request.GetName())
		return
	}

	// Keep it for the stand-in player; another slot is a bot's.
	if request.GetPlayer() != player.GetPlayer() {
		return
	}
	if s.tallies[mod] == nil {
		s.tallies[mod] = &metrics.Tally{}
	}
	s.tallies[mod].Add(declared, request.GetLabel(), request.GetValue())
}

// log reports one line the mod logged.
func (s *Sandbox) log(mod, text string) {
	s.event(&control.HostEvent{Body: &control.HostEvent_Log{Log: &control.ModLog{Mod: mod, Text: text}}})
}

// event reports one event.
func (s *Sandbox) event(event *control.HostEvent) {
	s.config.Events(event)
}

// close stops every mod and frees the compiled modules.
func (s *Sandbox) close() {
	// Report the player's metrics as the mods stop, as a server does when
	// the player leaves.
	for _, mod := range s.mods {
		if tally := s.tallies[mod.name]; tally != nil {
			s.log(mod.name, "metrics for "+strconv.FormatUint(player.GetSteamId(), 10)+": "+tally.Text())
		}
	}
	ctx := context.Background()
	for _, mod := range s.mods {
		if mod.mod != nil {
			_ = mod.mod.Close(ctx)
		}
	}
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
