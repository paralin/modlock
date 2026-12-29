package sandbox

import (
	"path/filepath"
	"strconv"

	"github.com/paralin/modlock/moddata/files"
	"github.com/paralin/modlock/moddata/metrics"
	"github.com/paralin/modlock/moddata/settings"
	"github.com/paralin/modlock/sandbox/hostcall"
	"github.com/paralin/modlock/sandbox/roster"
	"github.com/paralin/modlock/sandbox/world"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm"
	"github.com/paralin/modlock/src/wasm/effects"
	metricspb "github.com/paralin/modlock/src/wasm/metrics"
	"github.com/paralin/modlock/src/wasm/players"
	settingspb "github.com/paralin/modlock/src/wasm/settings"
	"github.com/paralin/modlock/src/wasm/ui"
	"github.com/pkg/errors"
)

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

// standIn returns the stand-in player's account and connection, and whether
// slot is theirs. A bot has no account, so nothing is kept for one.
func standIn(slot int32) (steamID uint64, generation uint32, ok bool) {
	return player.GetSteamId(), player.GetGeneration(), slot == player.GetPlayer()
}

// host stands in for the game server behind a session's mods. It reports what
// a server would, and keeps what the mods share and what a server keeps for a
// player. The session's goroutine owns it.
type host struct {
	// config describes the session.
	config Config
	// settings keeps the player's settings.
	settings *settings.File
	// tallies holds the player's metric totals, by mod.
	tallies map[string]*metrics.Tally
	// handoffs holds the state each mod left for its next build.
	handoffs map[handoffKey]string
	// scores ranks what the mods report to the scores service.
	scores *scoreboard
	// records opens the records the mods keep.
	records *records
	// roster seats the stand-in human and the bots the mods add.
	roster *roster.Roster
	// world holds the map's entities and the ones the mods create.
	world *world.World
}

// handoffKey names one mod's handoff state: the game's, or the player's.
type handoffKey struct {
	// mod is the mod's slug.
	mod string
	// player is set for the stand-in player's state.
	player bool
}

// newHost returns a host with the player seated and the map's entities placed.
// It logs settings that do not read and starts without them.
func newHost(config Config) *host {
	// Seat the player with nothing kept yet.
	h := &host{
		config:   config,
		tallies:  map[string]*metrics.Tally{},
		handoffs: map[handoffKey]string{},
		scores:   newScoreboard(),
		records:  &records{config: config.Persist, temporary: map[string]string{}},
		roster:   roster.New(player),
	}

	// Read the player's settings and the map.
	var err error
	if h.settings, err = settings.Open(config.Settings); err != nil {
		h.log("", "settings: "+err.Error()+"; starting without them")
	}
	h.world = world.New(mapEntities(config, func(text string) { h.log("", text) }), h.log)
	return h
}

// report reports one event.
func (h *host) report(event *control.HostEvent) {
	h.config.Events(event)
}

// log reports one line about mod, or about the session when mod is empty.
func (h *host) log(mod, text string) {
	h.report(&control.HostEvent{Body: &control.HostEvent_Log{Log: &control.ModLog{Mod: mod, Text: text}}})
}

// failed reports that mod failed with err.
func (h *host) failed(mod string, err error) {
	h.report(&control.HostEvent{Body: &control.HostEvent_Failed{Failed: &control.ModFailed{Mod: mod, Error: err.Error()}}})
}

// reportMetrics logs the player's totals of mod's metrics, if it added any, as
// a server reports them when the player leaves.
func (h *host) reportMetrics(mod string) {
	if tally := h.tallies[mod]; tally != nil {
		h.log(mod, "metrics for "+strconv.FormatUint(player.GetSteamId(), 10)+": "+tally.Text())
	}
}

// placed is what clear removed for one mod.
type placed struct {
	// bots are the bots it added.
	bots roster.Taken
	// world is what it placed in the world.
	world *world.Taken
}

// clear removes the bots mod added and what it placed in the world, as a
// server clears an unloading mod, and returns them for restore.
func (h *host) clear(mod string) placed {
	return placed{bots: h.roster.Take(mod), world: h.world.Take(mod)}
}

// restore puts back what clear removed.
func (h *host) restore(cleared placed) {
	h.world.Restore(cleared.world)
	h.roster.Restore(cleared.bots)
}

// guest is one instance of a mod as the host knows it. It answers the
// instance's host calls.
type guest struct {
	// host is the server the mod runs on.
	host *host
	// manifest is the mod's mod.json.
	manifest *wasm.Manifest
	// files are the files the mod reads and writes.
	files *files.Mod
	// services answers the instance's service calls.
	services *services
}

// newGuest admits an instance of the build at path. It fails when a service
// the mod needs has no provider.
func newGuest(h *host, path string, build *Build) (*guest, error) {
	// Give it the build's files, and its own directory for the ones it writes.
	g := &guest{host: h, manifest: build.Manifest, files: &files.Mod{Data: build.Data}}
	if h.config.Files != "" {
		g.files.Written = filepath.Join(h.config.Files, g.slug())
	}

	// Find who provides its services.
	var err error
	if g.services, err = newServices(h, path, build.Manifest); err != nil {
		return nil, err
	}
	return g, nil
}

// guestCalls holds what answers each host call that is neither the roster's
// nor the world's, by method.
var guestCalls = map[string]hostcall.Handler[*guest]{
	// Show the player something, or log it.
	"Log":           hostcall.Handle((*guest).logMessage),
	"Chat":          hostcall.Handle((*guest).chat),
	"CenterText":    hostcall.Handle((*guest).centerText),
	"Announce":      hostcall.Handle((*guest).announce),
	"ServerCommand": hostcall.Handle((*guest).serverCommand),
	"Ui":            hostcall.Handle((*guest).changeUI),

	// Keep something for the player or for the mod's next build.
	"PlayerSetting":    hostcall.Handle((*guest).playerSetting),
	"SetPlayerSetting": hostcall.Handle((*guest).setPlayerSetting),
	"AddMetric":        hostcall.Handle((*guest).addMetric),
	"Handoff":          hostcall.Handle((*guest).handOff),
	"HandedOff":        hostcall.Handle((*guest).handedOff),
	"PlayerHandoff":    hostcall.Handle((*guest).handOffPlayer),
	"PlayerHandedOff":  hostcall.Handle((*guest).playerHandedOff),

	// Read and write the mod's files.
	"ReadFile":      hostcall.Handle((*guest).readFile),
	"ReadFileBytes": hostcall.Handle((*guest).readFileBytes),
	"WriteFile":     hostcall.Handle((*guest).writeFile),

	// Call a service.
	"CallService": hostcall.Handle(func(g *guest, request *wasm.ServiceCall) (hostcall.Message, error) {
		return g.services.call(request)
	}),
	"StartServiceCall": hostcall.Handle(func(g *guest, request *wasm.StartServiceCallRequest) (hostcall.Message, error) {
		return g.services.start(request)
	}),
}

// answer answers one host call. A call that needs the game answers empty, as
// for a player without a hero.
func (g *guest) answer(call *wasm.Call) *wasm.Reply {
	if handle := guestCalls[call.GetMethod()]; handle != nil {
		return handle(g, call)
	}
	if reply := g.host.roster.Answer(g.slug(), call); reply != nil {
		return reply
	}
	if reply := g.host.world.Answer(g.manifest, call); reply != nil {
		return reply
	}
	return &wasm.Reply{}
}

// endServiceCalls delivers the end of each service call the instance started
// since it last ran, in call order, until deliver reports a failure.
func (g *guest) endServiceCalls(deliver func(end *wasm.ServiceRepliedEvent) bool) {
	for _, end := range g.services.takeEnded() {
		if !deliver(end) {
			return
		}
	}
}

// slug is the mod's slug.
func (g *guest) slug() string {
	return g.manifest.GetSlug()
}

// log reports one line about the mod.
func (g *guest) log(text string) {
	g.host.log(g.slug(), text)
}

// logMessage logs a line the mod wrote.
func (g *guest) logMessage(request *wasm.LogRequest) (hostcall.Message, error) {
	g.log(request.GetMessage())
	return nil, nil
}

// serverCommand logs a console command, which has no console to run in.
func (g *guest) serverCommand(request *wasm.ServerCommandRequest) (hostcall.Message, error) {
	g.log("server command: " + request.GetCommand())
	return nil, nil
}

// chat reports a chat message.
func (g *guest) chat(request *effects.ChatRequest) (hostcall.Message, error) {
	g.show(&control.PlayerMessage{Slot: request.GetPlayer(), Kind: control.MessageKind_MESSAGE_KIND_CHAT, Text: request.GetText()})
	return nil, nil
}

// centerText reports a text in the middle of the player's screen.
func (g *guest) centerText(request *effects.CenterTextRequest) (hostcall.Message, error) {
	g.show(&control.PlayerMessage{Slot: request.GetPlayer(), Kind: control.MessageKind_MESSAGE_KIND_CENTER, Text: request.GetText()})
	return nil, nil
}

// announce reports an announcement.
func (g *guest) announce(request *effects.AnnounceRequest) (hostcall.Message, error) {
	g.show(&control.PlayerMessage{
		Slot:  request.GetPlayer(),
		Kind:  control.MessageKind_MESSAGE_KIND_ANNOUNCEMENT,
		Title: request.GetTitle(),
		Text:  request.GetText(),
	})
	return nil, nil
}

// show reports a message the mod showed a player.
func (g *guest) show(message *control.PlayerMessage) {
	message.Mod = g.slug()
	g.host.report(&control.HostEvent{Body: &control.HostEvent_Message{Message: message}})
}

// changeUI reports a change to the interface the mod shows a player.
func (g *guest) changeUI(request *ui.UiRequest) (hostcall.Message, error) {
	g.host.report(&control.HostEvent{Body: &control.HostEvent_Ui{Ui: &control.UiChanged{
		Mod:    g.slug(),
		Slot:   request.GetPlayer(),
		Change: request.GetChange(),
	}}})
	return nil, nil
}

// playerSetting answers with a player's value of a setting the mod declares:
// the kept value while the setting accepts it, or its default. An undeclared
// setting reads empty.
func (g *guest) playerSetting(request *settingspb.PlayerSettingRequest) (hostcall.Message, error) {
	declared := settings.Find(g.manifest, request.GetKey())
	if declared == nil {
		return &settingspb.SettingResponse{}, nil
	}
	if steamID, _, ok := standIn(request.GetPlayer()); ok {
		if kept, ok := g.host.settings.Value(g.slug(), steamID, request.GetKey()); ok {
			if value, ok := settings.Canonical(declared, kept); ok {
				return &settingspb.SettingResponse{Value: value}, nil
			}
		}
	}
	return &settingspb.SettingResponse{Value: settings.Default(declared)}, nil
}

// setPlayerSetting keeps the player's new value of a setting the mod declares,
// and logs a value the setting refuses.
func (g *guest) setPlayerSetting(request *settingspb.SetPlayerSettingRequest) (hostcall.Message, error) {
	// Accept only a value of a declared setting.
	declared := settings.Find(g.manifest, request.GetKey())
	if declared == nil {
		g.log("mod.json declares no setting " + request.GetKey())
		return nil, nil
	}
	value, ok := settings.Canonical(declared, request.GetValue())
	if !ok {
		g.log(request.GetValue() + " is not a value of " + declared.GetLabel())
		return nil, nil
	}

	// Keep it for the player.
	if steamID, _, ok := standIn(request.GetPlayer()); ok {
		if err := g.host.settings.Store(g.slug(), steamID, request.GetKey(), value); err != nil {
			g.log("settings: " + err.Error())
		}
	}
	return nil, nil
}

// addMetric adds to the player's total of a metric the mod declares, and logs
// a call the declaration refuses.
func (g *guest) addMetric(request *metricspb.AddMetricRequest) (hostcall.Message, error) {
	// Count only a declared metric and label.
	declared := metrics.Find(g.manifest, request.GetName())
	if declared == nil {
		g.log("mod.json declares no metric " + request.GetName())
		return nil, nil
	}
	if !metrics.Labeled(declared, request.GetLabel()) {
		g.log(request.GetLabel() + " is not a label of metric " + request.GetName())
		return nil, nil
	}

	// Add it for the player.
	if _, _, ok := standIn(request.GetPlayer()); ok {
		tally := g.host.tallies[g.slug()]
		if tally == nil {
			tally = &metrics.Tally{}
			g.host.tallies[g.slug()] = tally
		}
		tally.Add(declared, request.GetLabel(), request.GetValue())
	}
	return nil, nil
}

// handoffLimit is the most handoff state a mod sets in one call, as a server
// allows.
const handoffLimit = 64 * 1024

// handOff keeps the game's state for the mod's next build.
func (g *guest) handOff(request *wasm.HandoffRequest) (hostcall.Message, error) {
	return nil, g.keepHandoff(handoffKey{mod: g.slug()}, player.GetPlayer(), request.GetText())
}

// handOffPlayer keeps a player's state for the mod's next build.
func (g *guest) handOffPlayer(request *wasm.HandoffPlayerRequest) (hostcall.Message, error) {
	return nil, g.keepHandoff(handoffKey{mod: g.slug(), player: true}, request.GetPlayer(), request.GetText())
}

// keepHandoff keeps text under key for the player in slot, or forgets what was
// kept when text is empty. A bot's slot keeps none.
func (g *guest) keepHandoff(key handoffKey, slot int32, text string) error {
	if len(text) > handoffLimit {
		return errors.New("handoff state is limited to 64 KiB")
	}
	if _, _, ok := standIn(slot); !ok {
		return nil
	}
	if text == "" {
		delete(g.host.handoffs, key)
	} else {
		g.host.handoffs[key] = text
	}
	return nil
}

// handedOff answers with the game's state the mod's last build kept.
func (g *guest) handedOff(*wasm.Empty) (hostcall.Message, error) {
	return &wasm.HandedOffResponse{Text: g.host.handoffs[handoffKey{mod: g.slug()}]}, nil
}

// playerHandedOff answers with a player's state the mod's last build kept.
func (g *guest) playerHandedOff(request *players.PlayerRequest) (hostcall.Message, error) {
	response := &wasm.HandedOffResponse{}
	if _, _, ok := standIn(request.GetPlayer()); ok {
		response.Text = g.host.handoffs[handoffKey{mod: g.slug(), player: true}]
	}
	return response, nil
}

// readFile answers with one of the mod's files as text, unset when it is
// missing.
func (g *guest) readFile(request *wasm.ReadFileRequest) (hostcall.Message, error) {
	text, found, err := g.files.Read(request.GetPath())
	if err != nil || !found {
		return &wasm.ReadFileResponse{}, err
	}
	return &wasm.ReadFileResponse{Text: &text}, nil
}

// readFileBytes answers with one of the mod's files as bytes, unset when it is
// missing.
func (g *guest) readFileBytes(request *wasm.ReadFileRequest) (hostcall.Message, error) {
	text, found, err := g.files.Read(request.GetPath())
	if err != nil || !found {
		return &wasm.ReadFileBytesResponse{}, err
	}
	return &wasm.ReadFileBytesResponse{Data: []byte(text)}, nil
}

// writeFile writes one of the mod's files.
func (g *guest) writeFile(request *wasm.WriteFileRequest) (hostcall.Message, error) {
	return nil, g.files.Write(request.GetPath(), request.GetText())
}
