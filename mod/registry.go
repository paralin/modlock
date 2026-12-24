package mod

import (
	"errors"
	"maps"
	"slices"
	"strings"
)

// Registry owns ordered callbacks and named command and service handlers.
// Its zero value accepts registrations. Host entries and registrations run on
// the same serial frame thread; a Registry does not synchronize callers.
// Registration during delivery preserves Go range semantics: each range uses
// its initial length. Deferred chat and UI delivery reads the list at execution.
// Each On method registers a handler as the package function of its name
// describes.
type Registry struct {
	// spawns holds hero-spawn callbacks in registration order.
	spawns []func(Player, *Pawn)
	// commands maps each registered command name to its handler.
	commands map[string]func(Player, string)
	// services maps each service the mod serves to its handler.
	services map[string]Service
	// modifiers maps each watched modifier event to its callbacks.
	modifiers map[string]callbacks[*ModifierFiredEvent]
	// damages holds the callbacks that may change or block a hit.
	damages []func(*DamageEvent) *DamageResult
	// pings holds the callbacks that may block or mute a ping.
	pings []func(*PingEvent) *PingResult

	// starts holds the start callbacks.
	starts callbacks[[]string]
	// worlds holds the world callbacks, which take the map's name.
	worlds callbacks[string]
	// inputs holds the watched button callbacks.
	inputs callbacks[*InputEvent]
	// restoreds holds the callbacks for the end of a hero's restore.
	restoreds callbacks[*RestoredEvent]
	// npcsRestoreds holds the callbacks for the end of an NPC restore.
	npcsRestoreds callbacks[error]
	// settings holds the setting callbacks.
	settings callbacks[*SettingChangedEvent]
	// languageChanges holds the language callbacks.
	languageChanges callbacks[*PlayerLanguageChangedEvent]
	// rosterWatches holds the player list callbacks.
	rosterWatches callbacks[[]*Connection]
	// frames holds the frame callbacks.
	frames callbacks[*FrameEvent]
	// chats holds the chat callbacks.
	chats callbacks[*ChatEvent]
	// joins holds the join callbacks.
	joins callbacks[*PlayerJoinedEvent]
	// leaves holds the leave callbacks.
	leaves callbacks[*PlayerLeftEvent]
	// aways holds the away callbacks.
	aways callbacks[*PlayerAwayEvent]
	// returns holds the return callbacks.
	returns callbacks[*PlayerReturnedEvent]
	// damageds holds the damaged callbacks.
	damageds callbacks[*DamagedEvent]
	// kills holds the kill callbacks.
	kills callbacks[*KillEvent]
	// casts holds the cast callbacks.
	casts callbacks[*AbilityCastEvent]
	// heals holds the heal callbacks.
	heals callbacks[*HealEvent]
	// levels holds the level callbacks.
	levels callbacks[*LevelEvent]
	// melees holds the melee callbacks.
	melees callbacks[*MeleeEvent]
	// parries holds the parry callbacks.
	parries callbacks[*ParryEvent]
	// launches holds the launch callbacks.
	launches callbacks[*LaunchEvent]
	// impacts holds the impact callbacks.
	impacts callbacks[*ImpactEvent]
	// landeds holds the landing callbacks.
	landeds callbacks[*LandedEvent]
	// presses holds the press callbacks.
	presses callbacks[*UiPressEvent]
	// changes holds the input change callbacks.
	changes callbacks[*UiInputEvent]
	// documents holds the document callbacks.
	documents callbacks[*UiDocumentEvent]
	// actions holds the game action callbacks.
	actions callbacks[*UiActionEvent]
	// overlays holds the overlay callbacks.
	overlays callbacks[*UiOverlayEvent]
	// placements holds the placement callbacks.
	placements callbacks[*UiPlacementEvent]
	// windows holds the list window callbacks.
	windows callbacks[*UiWindowEvent]
}

// callbacks are the handlers of one event in registration order.
type callbacks[E any] []func(E)

// add registers handler after the others.
func (c *callbacks[E]) add(handler func(E)) {
	*c = append(*c, handler)
}

// run calls each handler with the event.
func (c *callbacks[E]) run(event E) error {
	for _, handler := range *c {
		handler(event)
	}
	return nil
}

// later runs the handlers with the next frame, for an event that arrives
// while the server reads a client's commands. The server gives that work a
// CPU budget and drops the client when one handler spends it; slow work in a
// frame only delays that frame.
func (c *callbacks[E]) later(event E) error {
	After(0, func() { _ = c.run(event) })
	return nil
}

// RegisterCommand registers handler as Command does.
func (r *Registry) RegisterCommand(name string, handler func(p Player, args string)) {
	if r.commands == nil {
		r.commands = map[string]func(Player, string){}
	}
	r.commands[name] = handler
}

// RegisterService registers handler as Serve does.
func (r *Registry) RegisterService(service string, handler Service) {
	if r.services == nil {
		r.services = map[string]Service{}
	}
	r.services[service] = handler
}

// OnSpawn calls handler when the adapter reports a living hero entering play.
func (r *Registry) OnSpawn(handler func(Player, *Pawn)) {
	r.spawns = append(r.spawns, handler)
}

// Spawn delivers a spawn accepted by the adapter's duplicate filter.
func (r *Registry) Spawn(player Player, pawn *Pawn) {
	for _, handler := range r.spawns {
		handler(player, pawn)
	}
}

// OnStart registers a start handler.
func (r *Registry) OnStart(handler func(args []string)) { r.starts.add(handler) }

// OnWorld registers a world handler.
func (r *Registry) OnWorld(handler func(mapName string)) { r.worlds.add(handler) }

// OnPlayers registers a player list handler.
func (r *Registry) OnPlayers(handler func(players []*Connection)) { r.rosterWatches.add(handler) }

// OnNpcsRestored registers a handler for the end of an NPC restore.
func (r *Registry) OnNpcsRestored(handler func(err error)) { r.npcsRestoreds.add(handler) }

// OnInput registers a watched button handler.
func (r *Registry) OnInput(handler func(p Player, pressed, released uint64)) {
	r.inputs.add(func(event *InputEvent) {
		handler(PlayerOf(event.GetPlayer()), event.GetPressed(), event.GetReleased())
	})
}

// OnRestored registers a handler for the end of a hero's restore.
func (r *Registry) OnRestored(handler func(p Player, err error)) {
	r.restoreds.add(func(event *RestoredEvent) {
		handler(PlayerOf(event.GetPlayer()), errorOf(event.GetError()))
	})
}

// OnSettingChanged registers a setting handler.
func (r *Registry) OnSettingChanged(handler func(p Player, key, value string)) {
	r.settings.add(func(event *SettingChangedEvent) {
		handler(PlayerOf(event.GetPlayer()), event.GetKey(), event.GetValue())
	})
}

// OnPlayerLanguageChanged registers a language handler.
func (r *Registry) OnPlayerLanguageChanged(handler func(p Player, language string)) {
	r.languageChanges.add(func(event *PlayerLanguageChangedEvent) {
		handler(PlayerOf(event.GetPlayer()), event.GetLanguage())
	})
}

// OnDamage registers a handler that may block or change a hit.
func (r *Registry) OnDamage(handler func(hit *DamageEvent) *DamageResult) {
	r.damages = append(r.damages, handler)
}

// OnPing registers a handler that may block or mute a ping.
func (r *Registry) OnPing(handler func(ping *PingEvent) *PingResult) {
	r.pings = append(r.pings, handler)
}

// OnModifierEvent registers a handler of the named modifier event.
func (r *Registry) OnModifierEvent(name string, handler func(event *ModifierFiredEvent)) {
	if r.modifiers == nil {
		r.modifiers = map[string]callbacks[*ModifierFiredEvent]{}
	}
	r.modifiers[name] = append(r.modifiers[name], handler)
}

// OnFrame registers a frame handler.
func (r *Registry) OnFrame(handler func(f *FrameEvent)) { r.frames.add(handler) }

// OnChat registers a chat handler.
func (r *Registry) OnChat(handler func(line *ChatEvent)) { r.chats.add(handler) }

// OnPlayerJoin registers a join handler.
func (r *Registry) OnPlayerJoin(handler func(joined *PlayerJoinedEvent)) { r.joins.add(handler) }

// OnPlayerLeave registers a leave handler.
func (r *Registry) OnPlayerLeave(handler func(left *PlayerLeftEvent)) { r.leaves.add(handler) }

// OnPlayerAway registers an away handler.
func (r *Registry) OnPlayerAway(handler func(away *PlayerAwayEvent)) { r.aways.add(handler) }

// OnPlayerReturn registers a return handler.
func (r *Registry) OnPlayerReturn(handler func(returned *PlayerReturnedEvent)) {
	r.returns.add(handler)
}

// OnDamaged registers a damaged handler.
func (r *Registry) OnDamaged(handler func(hit *DamagedEvent)) { r.damageds.add(handler) }

// OnKill registers a kill handler.
func (r *Registry) OnKill(handler func(kill *KillEvent)) { r.kills.add(handler) }

// OnAbilityCast registers a cast handler.
func (r *Registry) OnAbilityCast(handler func(cast *AbilityCastEvent)) { r.casts.add(handler) }

// OnHeal registers a heal handler.
func (r *Registry) OnHeal(handler func(heal *HealEvent)) { r.heals.add(handler) }

// OnLevelChange registers a level handler.
func (r *Registry) OnLevelChange(handler func(change *LevelEvent)) { r.levels.add(handler) }

// OnMelee registers a melee handler.
func (r *Registry) OnMelee(handler func(swing *MeleeEvent)) { r.melees.add(handler) }

// OnParry registers a parry handler.
func (r *Registry) OnParry(handler func(parry *ParryEvent)) { r.parries.add(handler) }

// OnLaunch registers a launch handler.
func (r *Registry) OnLaunch(handler func(projectile *LaunchEvent)) { r.launches.add(handler) }

// OnImpact registers an impact handler.
func (r *Registry) OnImpact(handler func(impact *ImpactEvent)) { r.impacts.add(handler) }

// OnLanded registers a landing handler.
func (r *Registry) OnLanded(handler func(landing *LandedEvent)) { r.landeds.add(handler) }

// OnUiPress registers a press handler.
func (r *Registry) OnUiPress(handler func(event *UiPressEvent)) { r.presses.add(handler) }

// OnUiInput registers an input change handler.
func (r *Registry) OnUiInput(handler func(event *UiInputEvent)) { r.changes.add(handler) }

// OnUiDocument registers a document handler.
func (r *Registry) OnUiDocument(handler func(event *UiDocumentEvent)) { r.documents.add(handler) }

// OnUiAction registers a game action handler.
func (r *Registry) OnUiAction(handler func(event *UiActionEvent)) { r.actions.add(handler) }

// OnUiOverlay registers an overlay handler.
func (r *Registry) OnUiOverlay(handler func(event *UiOverlayEvent)) { r.overlays.add(handler) }

// OnUiPlacement registers a placement handler.
func (r *Registry) OnUiPlacement(handler func(event *UiPlacementEvent)) { r.placements.add(handler) }

// OnUiWindow registers a list window handler.
func (r *Registry) OnUiWindow(handler func(event *UiWindowEvent)) { r.windows.add(handler) }

// Start runs the start handlers and asks for the events the mod handles.
func (r *Registry) Start(event *StartEvent) (*StartResult, error) {
	// Timers run from frames, so the library always takes them.
	_ = r.starts.run(event.GetArgs())
	return &StartResult{
		Frames:  true,
		Damage:  len(r.damages) != 0,
		Damaged: len(r.damageds) != 0,
		Chat:    len(r.chats) != 0,
		Joins:   len(r.joins)+len(r.leaves)+len(r.aways)+len(r.returns) != 0,
		Casts:   len(r.casts) != 0,
		Kills:   len(r.kills) != 0,
		Heals:   len(r.heals) != 0,
		Levels:  len(r.levels) != 0,
		Melees:  len(r.melees) != 0,
		Parries: len(r.parries) != 0,
		Pings:   len(r.pings) != 0,

		ModifierEvents: r.modifierEvents(),
	}, nil
}

// modifierEvents names the modifier events the mod's handlers watch.
func (r *Registry) modifierEvents() []string {
	// Add the spawn event when only spawn handlers need it.
	names := slices.Collect(maps.Keys(r.modifiers))
	if _, ok := r.modifiers[respawnedEvent]; !ok && r.watchesSpawns() {
		names = append(names, respawnedEvent)
	}
	slices.Sort(names)
	return names
}

// watchesSpawns reports whether spawn delivery needs the game's modifier event.
func (r *Registry) watchesSpawns() bool { return len(r.spawns) != 0 }

// Command claims the command when a handler is registered for its name, and
// runs that handler with the next frame, as callbacks.later explains.
func (r *Registry) Command(event *CommandEvent) (*CommandResult, error) {
	// Split the command line into its name and arguments.
	name, args, _ := strings.Cut(strings.TrimSpace(event.GetLine()), " ")
	handler, ok := r.commands[name]
	if !ok {
		return &CommandResult{}, nil
	}

	// Keep this handler and player whatever the mod registers meanwhile.
	player, args := PlayerOf(event.GetPlayer()), strings.TrimSpace(args)
	After(0, func() { handler(player, args) })
	return &CommandResult{Claimed: true}, nil
}

// Serve runs the handler of the called service.
func (r *Registry) Serve(event *ServiceCall) (*ServiceReply, error) {
	// Find the most recently registered provider.
	handler, ok := r.services[event.GetService()]
	if !ok {
		return nil, errors.New("the mod serves no service " + event.GetService())
	}

	// Return its payload or preserve the provider's error.
	payload, err := handler(event.GetMethod(), event.GetPayload())
	if err != nil {
		return nil, err
	}
	return &ServiceReply{Payload: payload}, nil
}

// Damage chains the hit's amount through the damage handlers, stopping at the
// first that blocks it.
func (r *Registry) Damage(event *DamageEvent) (*DamageResult, error) {
	// Offer a copy, which carries each change to the next handler.
	hit := event.CloneVT()
	for _, handler := range r.damages {
		change := handler(hit)
		if change.GetBlock() {
			return change, nil
		}
		if change != nil && change.Amount != nil {
			hit.Amount = change.GetAmount()
		}
	}

	// Return an amount only when a handler changed it.
	if hit.GetAmount() == event.GetAmount() {
		return &DamageResult{}, nil
	}
	return &DamageResult{Amount: &hit.Amount}, nil
}

// Ping offers the ping to each ping handler, stopping at the first that
// blocks it; the others add the players they mute its voice line for, each
// once, in callback order.
func (r *Registry) Ping(event *PingEvent) (*PingResult, error) {
	// Keep the first occurrence of each muted slot.
	var muteVoice []int32
	muted := map[int32]struct{}{}
	for _, handler := range r.pings {
		result := handler(event)
		if result.GetBlock() {
			return &PingResult{Block: true}, nil
		}
		for _, slot := range result.GetMuteVoice() {
			if _, seen := muted[slot]; !seen {
				muted[slot] = struct{}{}
				muteVoice = append(muteVoice, slot)
			}
		}
	}
	return &PingResult{MuteVoice: muteVoice}, nil
}

// ModifierFired runs the handlers of the event's name.
func (r *Registry) ModifierFired(event *ModifierFiredEvent) error {
	handlers := r.modifiers[event.GetName()]
	return handlers.run(event)
}

// World runs the world handlers.
func (r *Registry) World(event *WorldEvent) error { return r.worlds.run(event.GetMap()) }

// NpcsRestored runs the handlers for the end of an NPC restore.
func (r *Registry) NpcsRestored(event *NpcsRestoredEvent) error {
	return r.npcsRestoreds.run(errorOf(event.GetError()))
}

// PlayersChanged notifies roster watchers after the adapter publishes the list.
func (r *Registry) PlayersChanged(players []*Connection) error { return r.rosterWatches.run(players) }

// Input runs the watched button handlers.
func (r *Registry) Input(event *InputEvent) error { return r.inputs.run(event) }

// Restored runs the handlers for the end of a hero's restore.
func (r *Registry) Restored(event *RestoredEvent) error { return r.restoreds.run(event) }

// SettingChanged runs the setting handlers.
func (r *Registry) SettingChanged(event *SettingChangedEvent) error { return r.settings.run(event) }

// PlayerLanguageChanged runs the language handlers.
func (r *Registry) PlayerLanguageChanged(event *PlayerLanguageChangedEvent) error {
	return r.languageChanges.run(event)
}

// Frame runs the frame handlers.
func (r *Registry) Frame(event *FrameEvent) error { return r.frames.run(event) }

// Chat runs the chat handlers with the next frame.
func (r *Registry) Chat(event *ChatEvent) error { return r.chats.later(event) }

// PlayerJoined runs the join handlers.
func (r *Registry) PlayerJoined(event *PlayerJoinedEvent) error { return r.joins.run(event) }

// PlayerLeft runs the leave handlers at once, so the leaving player's hero
// still reads.
func (r *Registry) PlayerLeft(event *PlayerLeftEvent) error { return r.leaves.run(event) }

// PlayerAway runs the away handlers.
func (r *Registry) PlayerAway(event *PlayerAwayEvent) error { return r.aways.run(event) }

// PlayerReturned runs the return handlers.
func (r *Registry) PlayerReturned(event *PlayerReturnedEvent) error { return r.returns.run(event) }

// Damaged runs the damaged handlers.
func (r *Registry) Damaged(event *DamagedEvent) error { return r.damageds.run(event) }

// Killed runs the kill handlers.
func (r *Registry) Killed(event *KillEvent) error { return r.kills.run(event) }

// AbilityCast runs the cast handlers.
func (r *Registry) AbilityCast(event *AbilityCastEvent) error { return r.casts.run(event) }

// Healed runs the heal handlers.
func (r *Registry) Healed(event *HealEvent) error { return r.heals.run(event) }

// LevelChanged runs the level handlers.
func (r *Registry) LevelChanged(event *LevelEvent) error { return r.levels.run(event) }

// Melee runs the melee handlers.
func (r *Registry) Melee(event *MeleeEvent) error { return r.melees.run(event) }

// Parried runs the parry handlers.
func (r *Registry) Parried(event *ParryEvent) error { return r.parries.run(event) }

// Launch runs the launch handlers.
func (r *Registry) Launch(event *LaunchEvent) error { return r.launches.run(event) }

// Impact runs the impact handlers.
func (r *Registry) Impact(event *ImpactEvent) error { return r.impacts.run(event) }

// Landed runs the landing handlers.
func (r *Registry) Landed(event *LandedEvent) error { return r.landeds.run(event) }

// UiPress runs the press handlers with the next frame.
func (r *Registry) UiPress(event *UiPressEvent) error { return r.presses.later(event) }

// UiInput runs the input change handlers with the next frame.
func (r *Registry) UiInput(event *UiInputEvent) error { return r.changes.later(event) }

// UiDocument runs the document handlers with the next frame.
func (r *Registry) UiDocument(event *UiDocumentEvent) error { return r.documents.later(event) }

// UiAction runs the game action handlers with the next frame.
func (r *Registry) UiAction(event *UiActionEvent) error { return r.actions.later(event) }

// UiOverlay runs the overlay handlers with the next frame.
func (r *Registry) UiOverlay(event *UiOverlayEvent) error { return r.overlays.later(event) }

// UiPlacement runs the placement handlers with the next frame.
func (r *Registry) UiPlacement(event *UiPlacementEvent) error { return r.placements.later(event) }

// UiWindow runs the list window handlers with the next frame.
func (r *Registry) UiWindow(event *UiWindowEvent) error { return r.windows.later(event) }
