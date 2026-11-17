// Package mod writes Modlock mods in Go. A mod registers its handlers in an
// init function; modlock-host compiles the module to a sandbox inside the game
// server and calls the handlers on the server's frame thread, one at a time.
//
//	package main
//
//	import "github.com/paralin/modlock/mod"
//
//	func init() {
//		mod.Command("hello", func(p mod.Player, args string) {
//			p.Chat("Hello from Go!")
//		})
//	}
//
//	func main() {}
//
// Build it with:
//
//	GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o hello.wasm
//
// The calls into the game and their types are generated from the schema in
// host.gen.go.
package mod

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/paralin/modlock/src/wasm"
	"github.com/paralin/modlock/src/wasm/players"
)

// Service answers calls to one service the mod serves: the method's name and
// payload in, the answer out.
type Service func(method string, payload []byte) ([]byte, error)

// handlers holds what the mod registered. A module is exactly one mod, and the
// host enters it through the modlock_event export, which has no receiver, so
// the module keeps one handlers value that init registers into and every event
// reads. Each list runs in registration order.
type handlers struct {
	// commands maps each registered command name to its handler.
	commands map[string]func(Player, string)
	// commandSites holds each command's profiled site.
	commandSites map[string]*site
	// services maps each service the mod serves to its handler.
	services map[string]Service
	// waiting maps each started service call's number to the function its
	// end runs.
	waiting map[uint64]func(reply []byte, err error)

	starts        []func(args []string)
	frames        []func(*FrameEvent)
	chats         []func(*ChatEvent)
	joins         []func(*PlayerJoinedEvent)
	leaves        []func(*PlayerLeftEvent)
	worlds        []func(mapName string)
	inputs        []func(p Player, pressed, released uint64)
	restoreds     []func(p Player, err error)
	npcsRestoreds []func(err error)
	damages       []func(*DamageEvent) *DamageResult
	damageds      []func(*DamagedEvent)
	kills         []func(*KillEvent)
	casts         []func(*AbilityCastEvent)
	heals         []func(*HealEvent)
	levels        []func(*LevelEvent)
	melees        []func(*MeleeEvent)
	parries       []func(*ParryEvent)
	modifiers     map[string][]func(*ModifierFiredEvent)
	launches      []func(*LaunchEvent)
	impacts       []func(*ImpactEvent)
	landeds       []func(*LandedEvent)
	settings      []func(p Player, key, value string)
	presses       []func(p Player, node string)
	changes       []func(*UiInputEvent)
	rosterWatches []func(players []*Connection)

	// roster is the player list the host last reported, or nil before one.
	roster []*Connection
	// rosters counts the player lists the host reported, so a Cast settles
	// joins and leaves only after a new one.
	rosters uint64
	// generations holds each slot's connection generation in the last player
	// list, and tenures counts the connections each slot has lost since the
	// mod started, so PlayerOf tells a newcomer from the one who left.
	generations map[int32]uint32
	tenures     map[int32]uint32

	// result holds the last encoded Reply until the host has copied it.
	result []byte
}

// registered is the mod's single set of handlers.
var registered = &handlers{
	commands:     map[string]func(Player, string){},
	commandSites: map[string]*site{},
	services:     map[string]Service{},
	waiting:      map[uint64]func(reply []byte, err error){},
	generations:  map[int32]uint32{},
	tenures:      map[int32]uint32{},
}

// Command calls handler when a player types /name in chat. The handler runs
// with the next server frame, before the frame handlers, and receives the
// text after the name, trimmed of surrounding spaces. Registering a name
// again replaces its handler.
func Command(name string, handler func(p Player, args string)) {
	// A name registered again keeps its first site, so replacing a handler
	// each frame reads no stack.
	registered.commands[name] = handler
	if _, ok := registered.commandSites[name]; !ok {
		registered.commandSites[name] = trackOne("Command /" + name)
	}
}

// Serve answers the host's calls to service with handler. Registering a
// service again replaces its handler.
func Serve(service string, handler Service) {
	registered.services[service] = handler
}

// ServiceError ends a started service call without an answer: Failure says
// why and Message describes it.
type ServiceError struct {
	Failure ServiceFailure
	Message string
}

// Error returns the failure's description.
func (e *ServiceError) Error() string {
	return e.Message
}

// CallServiceLater calls method of a service the host provides and returns
// at once; done runs in a later frame with the answer, or with a
// *ServiceError when the service refused, the call waited past timeout or
// nobody provides the service. A zero timeout waits the host's longest, 30
// seconds. done runs exactly once while the mod runs; calls still waiting
// when the mod stops end with it.
func CallServiceLater(service, method string, payload []byte, timeout time.Duration, done func(reply []byte, err error)) {
	// A call the host refuses to start ends in the next frame as well, so
	// done never runs before this returns.
	call, err := StartServiceCall(service, method, payload, uint32(timeout.Milliseconds()))
	if err != nil {
		After(0, func() { done(nil, &ServiceError{Failure: ServiceFailureUnavailable, Message: err.Error()}) })
		return
	}
	registered.waiting[call] = done
}

// OnStart calls handler once when the server starts the mod, with the
// arguments that follow -- on the modlock-host command line.
func OnStart(handler func(args []string)) {
	registered.starts = append(registered.starts, handler)
	track("OnStart")
}

// OnFrame calls handler once per server frame.
func OnFrame(handler func(f *FrameEvent)) {
	registered.frames = append(registered.frames, handler)
	track("OnFrame")
}

// OnChat calls handler with each chat line a player writes, commands
// included, on the next server frame.
func OnChat(handler func(line *ChatEvent)) {
	registered.chats = append(registered.chats, handler)
	track("OnChat")
}

// OnPlayerJoin calls handler once for each player the mod serves when they
// are ready: a human who finished joining, a bot once added, and at start
// each player already in the game.
func OnPlayerJoin(handler func(joined *PlayerJoinedEvent)) {
	registered.joins = append(registered.joins, handler)
	track("OnPlayerJoin")
}

// OnPlayerLeave calls handler once for each joined player who leaves the mod,
// with the reason the server dropped them when it gave one. A player who
// disconnects still has their slot and hero during the call. A player the mod
// stops serving leaves too, with Disconnected false.
func OnPlayerLeave(handler func(left *PlayerLeftEvent)) {
	registered.leaves = append(registered.leaves, handler)
	track("OnPlayerLeave")
}

// OnWorld calls handler with the map's name each time a world loads, and at
// start when one already has. Objects and bots from an earlier world are gone
// by then.
func OnWorld(handler func(mapName string)) {
	registered.worlds = append(registered.worlds, handler)
	track("OnWorld")
}

// OnInput calls handler with the watched buttons a player pressed and
// released, as Button bits, before the next frame. A button is held from its
// press until its release.
func OnInput(handler func(p Player, pressed, released uint64)) {
	registered.inputs = append(registered.inputs, handler)
	track("OnInput")
}

// OnRestored calls handler when a player's Player.RestoreHero ends: err is
// nil once the target held for a second, or says why it did not.
func OnRestored(handler func(p Player, err error)) {
	registered.restoreds = append(registered.restoreds, handler)
	track("OnRestored")
}

// OnNpcsRestored calls handler when RestoreNpcs ends: err is nil once the map
// holds every target, or says why it does not.
func OnNpcsRestored(handler func(err error)) {
	registered.npcsRestoreds = append(registered.npcsRestoreds, handler)
	track("OnNpcsRestored")
}

// OnDamage calls handler before each hit lands, so it can block the hit or
// change its damage by returning a result; nil lets the hit through. Later
// handlers see the earlier ones' amount.
func OnDamage(handler func(hit *DamageEvent) *DamageResult) {
	registered.damages = append(registered.damages, handler)
	track("OnDamage")
}

// OnDamaged calls handler on the frame after each hit lands.
func OnDamaged(handler func(hit *DamagedEvent)) {
	registered.damageds = append(registered.damageds, handler)
	track("OnDamaged")
}

// OnKill calls handler after each hit that kills a hero or a unit, before the
// next frame. The kill names both entities and the player of each: a slot of
// -1 is a unit's, or a hazard's for the attacker.
func OnKill(handler func(kill *KillEvent)) {
	registered.kills = append(registered.kills, handler)
	track("OnKill")
}

// OnAbilityCast calls handler after each ability the game executes, before
// the next frame: a hero's abilities and the items a player activates, at
// the moment the cast takes effect.
func OnAbilityCast(handler func(cast *AbilityCastEvent)) {
	registered.casts = append(registered.casts, handler)
	track("OnAbilityCast")
}

// OnHeal calls handler after each heal, before the next frame: health a hero
// or unit regained at once from an ability, an item or lifesteal. Regeneration
// calls nothing, including what abilities such as Siphon Life restore as
// regeneration, and neither do the mod's own heal and a heal at full health.
// The heal names the entity healed, the healer and ability when the game
// names them, and the player of each: a slot of -1 is a unit's, or no one's.
func OnHeal(handler func(heal *HealEvent)) {
	registered.heals = append(registered.heals, handler)
	track("OnHeal")
}

// OnLevelChange calls handler as each hero reaches a new level, before the
// next frame.
func OnLevelChange(handler func(change *LevelEvent)) {
	registered.levels = append(registered.levels, handler)
	track("OnLevelChange")
}

// OnMelee calls handler after each melee swing, before the next frame, with
// whether it was heavy and the entities it struck, none for a miss.
func OnMelee(handler func(swing *MeleeEvent)) {
	registered.melees = append(registered.melees, handler)
	track("OnMelee")
}

// OnParry calls handler after each parry that catches a melee swing, before
// the next frame, naming the hero that parried and the attacker it caught.
func OnParry(handler func(parry *ParryEvent)) {
	registered.parries = append(registered.parries, handler)
	track("OnParry")
}

// OnModifierEvent calls handler each time the game fires the modifier event
// with this EModifierEvent name, such as ABILITY_CAST_STARTED, PARRY_SUCCESS
// or PLAYER_RESPAWNED, before the next frame. Register before the mod
// starts. A name the running game lacks is logged once and never fires.
func OnModifierEvent(name string, handler func(event *ModifierFiredEvent)) {
	if registered.modifiers == nil {
		registered.modifiers = map[string][]func(*ModifierFiredEvent){}
	}
	registered.modifiers[name] = append(registered.modifiers[name], handler)
	track("OnModifierEvent " + name)
}

// OnLaunch calls handler with each watched projectile's first frame, before
// the next frame. WatchProjectiles names the projectiles.
func OnLaunch(handler func(projectile *LaunchEvent)) {
	registered.launches = append(registered.launches, handler)
	track("OnLaunch")
}

// OnImpact calls handler when a watched projectile strikes something, inside
// the game's impact: its calls apply before the game continues.
func OnImpact(handler func(impact *ImpactEvent)) {
	registered.impacts = append(registered.impacts, handler)
	track("OnImpact")
}

// OnLanded calls handler when a hero lands under the manifest's QuakeWorld
// movement, before the next frame.
func OnLanded(handler func(landing *LandedEvent)) {
	registered.landeds = append(registered.landeds, handler)
	track("OnLanded")
}

// OnSettingChanged calls handler when a player's setting changes outside the
// mod, such as on the player's profile. The mod's own Player.SetSetting calls
// do not reach it.
func OnSettingChanged(handler func(p Player, key, value string)) {
	registered.settings = append(registered.settings, handler)
	track("OnSettingChanged")
}

// OnUiPress calls handler with the node id of each button a player presses in
// the mod's interface, with the next server frame. Package ui registers it to
// run the buttons' handlers.
func OnUiPress(handler func(p Player, node string)) {
	registered.presses = append(registered.presses, handler)
	track("OnUiPress")
}

// OnUiInput calls handler with each change a player makes to an input in the
// mod's interface, with the next server frame. Package ui registers it to run
// the inputs' handlers.
func OnUiInput(handler func(event *UiInputEvent)) {
	registered.changes = append(registered.changes, handler)
	track("OnUiInput")
}

// OnPlayers calls handler with each player list the host reports, before the
// event it arrives with. A slot whose generation changed holds a new
// connection.
func OnPlayers(handler func(players []*Connection)) {
	registered.rosterWatches = append(registered.rosterWatches, handler)
	track("OnPlayers")
}

// Start runs the start handlers and asks for the events the mod handles.
func (h *handlers) Start(event *StartEvent) (*StartResult, error) {
	eachTimed(h.starts, "OnStart", event.GetArgs())
	// Timers run from frames, so the library always takes them.
	return &StartResult{
		Frames:  true,
		Damage:  len(h.damages) != 0,
		Damaged: len(h.damageds) != 0,
		Chat:    len(h.chats) != 0,
		Joins:   len(h.joins) != 0 || len(h.leaves) != 0,
		Casts:   len(h.casts) != 0,
		Kills:   len(h.kills) != 0,
		Heals:   len(h.heals) != 0,
		Levels:  len(h.levels) != 0,
		Melees:  len(h.melees) != 0,
		Parries: len(h.parries) != 0,

		ModifierEvents: h.modifierEvents(),
	}, nil
}

// modifierEvents names the modifier events the mod's handlers watch.
func (h *handlers) modifierEvents() []string {
	names := slices.Collect(maps.Keys(h.modifiers))
	if _, ok := h.modifiers[respawnedEvent]; !ok && len(spawns.handlers) != 0 {
		names = append(names, respawnedEvent)
	}
	slices.Sort(names)
	return names
}

// Frame runs the timers that came due and the frame handlers.
func (h *handlers) Frame(event *FrameEvent) error {
	if profiling {
		timed(frameTimes, func() { h.frame(event) })
		return nil
	}
	h.frame(event)
	return nil
}

// frame runs the timers that came due and the frame handlers.
func (h *handlers) frame(event *FrameEvent) {
	advanceTimers(event.GetTimeSeconds())
	spawns.frame++
	eachTimed(h.frames, "OnFrame", event)
}

// Command runs the handler registered for the command's name and claims the
// command when one exists.
func (h *handlers) Command(event *CommandEvent) (*CommandResult, error) {
	// Split the command line into its name and arguments.
	name, args, _ := strings.Cut(strings.TrimSpace(event.GetLine()), " ")
	handler, ok := h.commands[name]
	if !ok {
		return &CommandResult{}, nil
	}

	// Claim the command and run its handler with the next frame. The server
	// reads a client's commands under a CPU budget and drops the client when
	// one handler spends it; slow work in a frame only delays that frame.
	player, args := PlayerOf(event.GetPlayer()), strings.TrimSpace(args)
	var at *site
	if profiling {
		at = h.commandSites[name]
	}
	soon(func() {
		if profiling && at != nil {
			timed(at, func() { handler(player, args) })
			return
		}
		handler(player, args)
	})
	return &CommandResult{Claimed: true}, nil
}

// Chat runs the chat handlers with the next frame, since the line arrives
// under the same CPU budget as a command.
func (h *handlers) Chat(event *ChatEvent) error {
	soon(func() { eachTimed(h.chats, "OnChat", event) })
	return nil
}

// World runs the world handlers.
func (h *handlers) World(event *WorldEvent) error {
	eachTimed(h.worlds, "OnWorld", event.GetMap())
	return nil
}

// UiPress runs the press handlers with the next frame, since a press arrives
// under the same CPU budget as a command.
func (h *handlers) UiPress(event *UiPressEvent) error {
	player, node := PlayerOf(event.GetPlayer()), event.GetNode()
	soon(func() {
		if profiling {
			eachWith(h.presses, sitesOf["OnUiPress"], func(handler func(Player, string)) { handler(player, node) })
			return
		}
		for _, handler := range h.presses {
			handler(player, node)
		}
	})
	return nil
}

// UiInput runs the input handlers with the next frame, as a press does.
func (h *handlers) UiInput(event *UiInputEvent) error {
	soon(func() { eachTimed(h.changes, "OnUiInput", event) })
	return nil
}

// Serve runs the handler of the called service.
func (h *handlers) Serve(event *ServiceCall) (*ServiceReply, error) {
	// Find the service's handler; the profiler's is built in.
	handler, ok := h.services[event.GetService()]
	if !ok && event.GetService() == profileService {
		handler, ok = func(method string, _ []byte) ([]byte, error) { return readProfile(method) }, true
	}
	if !ok {
		return nil, errors.New("the mod serves no service " + event.GetService())
	}
	payload, err := handler(event.GetMethod(), event.GetPayload())
	if err != nil {
		return nil, err
	}
	return &ServiceReply{Payload: payload}, nil
}

// Damage chains the hit's amount through the damage handlers, stopping at the
// first that blocks it.
func (h *handlers) Damage(event *DamageEvent) (*DamageResult, error) {
	// Pass the hit through each handler, timed while profiling.
	hit := event.CloneVT()
	var at []*site
	if profiling {
		at = sitesOf["OnDamage"]
	}
	for i, handler := range h.damages {
		var change *DamageResult
		if i < len(at) {
			change = timedDamage(at[i], handler, hit)
		} else {
			change = handler(hit)
		}
		if change.GetBlock() {
			return change, nil
		}
		if change != nil && change.Amount != nil {
			hit.Amount = change.GetAmount()
		}
	}
	if hit.GetAmount() == event.GetAmount() {
		return &DamageResult{}, nil
	}
	return &DamageResult{Amount: &hit.Amount}, nil
}

// timedDamage calls one damage handler with hit, timed against at. It holds
// the closure timed needs, so the handler's change escapes only while
// profiling.
func timedDamage(at *site, handler func(*DamageEvent) *DamageResult, hit *DamageEvent) (change *DamageResult) {
	timed(at, func() { change = handler(hit) })
	return change
}

// Damaged runs the damaged handlers.
func (h *handlers) Damaged(event *DamagedEvent) error {
	eachTimed(h.damageds, "OnDamaged", event)
	return nil
}

// Killed runs the kill handlers.
func (h *handlers) Killed(event *KillEvent) error {
	eachTimed(h.kills, "OnKill", event)
	return nil
}

// AbilityCast runs the cast handlers.
func (h *handlers) AbilityCast(event *AbilityCastEvent) error {
	eachTimed(h.casts, "OnAbilityCast", event)
	return nil
}

// Healed runs the heal handlers.
func (h *handlers) Healed(event *HealEvent) error {
	eachTimed(h.heals, "OnHeal", event)
	return nil
}

// LevelChanged runs the level handlers.
func (h *handlers) LevelChanged(event *LevelEvent) error {
	eachTimed(h.levels, "OnLevelChange", event)
	return nil
}

// Melee runs the melee handlers.
func (h *handlers) Melee(event *MeleeEvent) error {
	eachTimed(h.melees, "OnMelee", event)
	return nil
}

// Parried runs the parry handlers.
func (h *handlers) Parried(event *ParryEvent) error {
	eachTimed(h.parries, "OnParry", event)
	return nil
}

// ModifierFired tells the spawn handlers of a respawn, then runs the
// handlers of the event's name.
func (h *handlers) ModifierFired(event *ModifierFiredEvent) error {
	if event.GetName() == respawnedEvent && len(spawns.handlers) != 0 {
		respawned(PlayerOf(event.GetPlayer()))
	}
	listed := h.modifiers[event.GetName()]
	if !profiling {
		for _, handler := range listed {
			handler(event)
		}
		return nil
	}
	eachTimed(listed, "OnModifierEvent "+event.GetName(), event)
	return nil
}

// Input runs the input handlers.
func (h *handlers) Input(event *InputEvent) error {
	if profiling {
		eachWith(h.inputs, sitesOf["OnInput"], func(handler func(Player, uint64, uint64)) {
			handler(PlayerOf(event.GetPlayer()), event.GetPressed(), event.GetReleased())
		})
		return nil
	}
	for _, handler := range h.inputs {
		handler(PlayerOf(event.GetPlayer()), event.GetPressed(), event.GetReleased())
	}
	return nil
}

// Restored runs the restored handlers.
func (h *handlers) Restored(event *RestoredEvent) error {
	err := errorOf(event.GetError())
	if profiling {
		eachWith(h.restoreds, sitesOf["OnRestored"], func(handler func(Player, error)) { handler(PlayerOf(event.GetPlayer()), err) })
		return nil
	}
	for _, handler := range h.restoreds {
		handler(PlayerOf(event.GetPlayer()), err)
	}
	return nil
}

// NpcsRestored runs the NPC restored handlers.
func (h *handlers) NpcsRestored(event *NpcsRestoredEvent) error {
	err := errorOf(event.GetError())
	eachTimed(h.npcsRestoreds, "OnNpcsRestored", err)
	return nil
}

// ServiceReplied ends one started service call.
func (h *handlers) ServiceReplied(event *ServiceRepliedEvent) error {
	// Find the call and forget it, then pass its reply or failure on.
	done, ok := h.waiting[event.GetCall()]
	if !ok {
		return nil
	}
	delete(h.waiting, event.GetCall())
	if event.GetFailure() != ServiceFailureNone {
		done(nil, &ServiceError{Failure: event.GetFailure(), Message: event.GetError()})
		return nil
	}
	done(event.GetPayload(), nil)
	return nil
}

// Launch runs the launch handlers.
func (h *handlers) Launch(event *LaunchEvent) error {
	eachTimed(h.launches, "OnLaunch", event)
	return nil
}

// Impact runs the impact handlers.
func (h *handlers) Impact(event *ImpactEvent) error {
	eachTimed(h.impacts, "OnImpact", event)
	return nil
}

// Landed runs the landing handlers.
func (h *handlers) Landed(event *LandedEvent) error {
	eachTimed(h.landeds, "OnLanded", event)
	return nil
}

// SettingChanged runs the setting handlers.
func (h *handlers) SettingChanged(event *SettingChangedEvent) error {
	if profiling {
		eachWith(h.settings, sitesOf["OnSettingChanged"], func(handler func(Player, string, string)) {
			handler(PlayerOf(event.GetPlayer()), event.GetKey(), event.GetValue())
		})
		return nil
	}
	for _, handler := range h.settings {
		handler(PlayerOf(event.GetPlayer()), event.GetKey(), event.GetValue())
	}
	return nil
}

// PlayersChanged keeps the reported player list for Players, and ends the
// tenure of each slot whose connection left or was replaced, so PlayerOf
// gives the next holder a different Player. The host reports the list before
// any event once it changed, so every event's Player names its connection.
func (h *handlers) PlayersChanged(event *PlayersChangedEvent) error {
	// Keep the list.
	h.roster = event.GetPlayers()
	if h.roster == nil {
		h.roster = []*Connection{}
	}
	h.rosters++

	// End each tenure whose connection is gone, then note the new list's.
	current := make(map[int32]uint32, len(h.roster))
	for _, connection := range h.roster {
		current[connection.GetPlayer()] = connection.GetGeneration()
	}
	for slot, generation := range h.generations {
		if held, ok := current[slot]; !ok || held != generation {
			h.tenures[slot]++
		}
	}
	h.generations = current

	// Tell the watchers.
	eachTimed(h.rosterWatches, "OnPlayers", h.roster)
	return nil
}

// PlayerJoined runs the join handlers.
func (h *handlers) PlayerJoined(event *PlayerJoinedEvent) error {
	eachTimed(h.joins, "OnPlayerJoin", event)
	return nil
}

// PlayerLeft runs the leave handlers at once, so the leaving player's hero
// still reads.
func (h *handlers) PlayerLeft(event *PlayerLeftEvent) error {
	eachTimed(h.leaves, "OnPlayerLeave", event)
	return nil
}

// roster returns the player list the host last reported, or asks for it.
func roster() []*Connection {
	if held := registered.roster; held != nil {
		return held
	}
	held, _ := Players()
	return held
}

// Player addresses one connected player by their server slot. Two Players
// are equal only when they name the same connection: a person who takes a
// slot another left gets a different Player, so a map keyed by Player never
// hands the newcomer the entry of the one who left. PlayerOf makes one; the
// zero Player names nobody.
type Player struct {
	// slot identifies the player on the server.
	slot int32
	// tenure is one more than the number of connections the slot had lost
	// when the Player was made, so it is zero only in the zero Player.
	tenure uint32
}

// PlayerOf returns the Player of the connection that holds slot now, equal
// to every other Player made for that connection.
func PlayerOf(slot int32) Player {
	return Player{slot: slot, tenure: registered.tenures[slot] + 1}
}

// Slot returns the server slot the player holds.
func (p Player) Slot() int32 {
	return p.slot
}

// Connection returns the player's connection: their name, Steam ID, whether
// they are a bot and whether they finished joining. It returns nil when
// nobody holds the slot.
func (p Player) Connection() *Connection {
	for _, connection := range roster() {
		if connection.GetPlayer() == p.slot {
			return connection
		}
	}
	return nil
}

// ConnectionOfSteamID returns the connection of the account with a Steam ID,
// or nil when it is not connected. Its GetPlayer is the slot of the Player to
// call.
func ConnectionOfSteamID(steamID uint64) *Connection {
	for _, connection := range roster() {
		if connection.GetSteamId() == steamID {
			return connection
		}
	}
	return nil
}

// Players lists the occupied player slots in slot order. It answers from the
// roster the host last reported, and asks the host until a report arrives.
func Players() ([]*Connection, error) {
	if registered.roster != nil {
		return slices.Clone(registered.roster), nil
	}
	response := &players.PlayersResponse{}
	if err := invoke("Players", &wasm.Empty{}, response); err != nil {
		return nil, err
	}
	return response.GetPlayers(), nil
}

// errorOf returns message as an error, or nil when it is empty.
func errorOf(message string) error {
	if message == "" {
		return nil
	}
	return errors.New(message)
}
