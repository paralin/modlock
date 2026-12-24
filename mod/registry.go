package mod

import (
	"errors"
	"maps"
	"slices"
	"strings"
)

// Registry holds a mod's handlers and delivers the host's events to them. Each
// On method registers a handler as the package's function of that name does,
// whose comment describes the event. The zero Registry accepts registrations.
//
// Host entries and registrations run on the same serial frame thread, so a
// Registry does not synchronize callers.
type Registry struct {
	subscription
	playerEvents
	combatEvents
	uiEvents

	// commands maps each registered command name to its handler.
	commands map[string]func(Player, string)
	// services maps each service the mod serves to its handler.
	services map[string]Service

	// starts hear the mod start, with its arguments.
	starts handlerList[[]string]
	// frames hear each server frame.
	frames handlerList[*FrameEvent]
	// chats hear each chat line.
	chats handlerList[*ChatEvent]
	// worlds hear each map that loads, by name.
	worlds handlerList[string]
	// npcRestores hear each RestoreNpcs end, with why it failed or nil.
	npcRestores handlerList[error]
}

// subscription holds the events the mod asked the host for.
type subscription struct {
	// asked is Start's answer, or nil before the mod starts.
	asked *StartResult
}

// misses reports whether the mod started without asking for the event that
// wants reads, so the host never sends it.
func (s subscription) misses(wants func(*StartResult) bool) bool {
	return s.asked != nil && !wants(s.asked)
}

// warnLate logs that a handler registered with the named function never runs,
// when the mod misses its event.
func (s subscription) warnLate(name string, wants func(*StartResult) bool) {
	if s.misses(wants) {
		Log(name, " was called after the mod started and has no effect: call it from init or in OnStart")
	}
}

// wantsModifier returns a reader of whether the mod asked for the modifier
// event of a name.
func wantsModifier(name string) func(*StartResult) bool {
	return func(asked *StartResult) bool {
		return slices.Contains(asked.GetModifierEvents(), name)
	}
}

// handlerList holds one event's handlers in registration order.
type handlerList[E any] []func(E)

// add appends handler to the list.
func (l *handlerList[E]) add(handler func(E)) {
	*l = append(*l, handler)
}

// run calls each handler with event. A handler added meanwhile waits for the
// next event, since the range keeps the length it began with. The error is
// always nil: the host's entries return one, and no handler here can fail.
func (l handlerList[E]) run(event E) error {
	for _, handler := range l {
		handler(event)
	}
	return nil
}

// runNextFrame calls each handler with event in the next frame, those added
// before then included. The server reads what a client sends under a CPU
// budget and drops the client when one handler spends it; slow work in a frame
// only delays that frame.
func (l *handlerList[E]) runNextFrame(event E) error {
	After(0, func() { _ = l.run(event) })
	return nil
}

// RegisterCommand registers a chat command's handler, as Command does.
func (r *Registry) RegisterCommand(name string, handler func(p Player, args string)) {
	if r.commands == nil {
		r.commands = map[string]func(Player, string){}
	}
	r.commands[name] = handler
}

// RegisterService registers a service's handler, as the package's Serve does.
func (r *Registry) RegisterService(service string, handler Service) {
	if r.services == nil {
		r.services = map[string]Service{}
	}
	r.services[service] = handler
}

// OnStart registers a handler of the mod's start.
func (r *Registry) OnStart(handler func(args []string)) { r.starts.add(handler) }

// OnFrame registers a handler of each server frame.
func (r *Registry) OnFrame(handler func(f *FrameEvent)) { r.frames.add(handler) }

// OnChat registers a handler of each chat line.
func (r *Registry) OnChat(handler func(line *ChatEvent)) {
	r.warnLate("OnChat", (*StartResult).GetChat)
	r.chats.add(handler)
}

// OnWorld registers a handler of each world that loads.
func (r *Registry) OnWorld(handler func(mapName string)) { r.worlds.add(handler) }

// OnNpcsRestored registers a handler of each RestoreNpcs that ends.
func (r *Registry) OnNpcsRestored(handler func(err error)) { r.npcRestores.add(handler) }

// Start runs the start handlers and asks for the events the mod handles, those
// the start handlers registered included.
func (r *Registry) Start(event *StartEvent) (*StartResult, error) {
	// The handlers may register more, so they run before the lists are read.
	_ = r.starts.run(event.GetArgs())

	// Timers run from frames, so the library always takes them.
	asked := &StartResult{
		Frames:  true,
		Damage:  len(r.damages) != 0,
		Damaged: len(r.damageds) != 0,
		Chat:    len(r.chats) != 0,
		Joins:   len(r.joins) != 0 || len(r.leaves) != 0 || len(r.aways) != 0 || len(r.returns) != 0,
		Casts:   len(r.casts) != 0,
		Kills:   len(r.kills) != 0,
		Heals:   len(r.heals) != 0,
		Levels:  len(r.levels) != 0,
		Melees:  len(r.melees) != 0,
		Parries: len(r.parries) != 0,
		Pings:   len(r.pings) != 0,

		ModifierEvents: r.modifierEvents(),
	}

	// Keep the answer where each group of handlers registers, so a handler
	// added from now on can tell that its event never comes.
	r.asked, r.playerEvents.asked, r.combatEvents.asked = asked, asked, asked
	return asked, nil
}

// modifierEvents names the modifier events the mod's handlers watch. Spawns
// arrive as one, so a spawn handler watches it too.
func (r *Registry) modifierEvents() []string {
	names := slices.Collect(maps.Keys(r.modifiers))
	if _, ok := r.modifiers[respawnedEvent]; !ok && r.watchesSpawns() {
		names = append(names, respawnedEvent)
	}
	slices.Sort(names)
	return names
}

// Frame runs the frame handlers.
func (r *Registry) Frame(event *FrameEvent) error { return r.frames.run(event) }

// Command runs the handler registered for the command's name in the next
// frame, as runNextFrame does, and claims the command when one exists.
func (r *Registry) Command(event *CommandEvent) (*CommandResult, error) {
	// Split the command line into its name and arguments.
	name, args, _ := strings.Cut(strings.TrimSpace(event.GetLine()), " ")
	handler, ok := r.commands[name]
	if !ok {
		return &CommandResult{}, nil
	}

	// Run the handler found now, even if a later one replaces it by then.
	player, args := PlayerOf(event.GetPlayer()), strings.TrimSpace(args)
	After(0, func() { handler(player, args) })
	return &CommandResult{Claimed: true}, nil
}

// Chat runs the chat handlers in the next frame.
func (r *Registry) Chat(event *ChatEvent) error { return r.chats.runNextFrame(event) }

// World runs the world handlers.
func (r *Registry) World(event *WorldEvent) error { return r.worlds.run(event.GetMap()) }

// NpcsRestored runs the NPC restored handlers.
func (r *Registry) NpcsRestored(event *NpcsRestoredEvent) error {
	return r.npcRestores.run(errorOf(event.GetError()))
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

// playerEvents holds the handlers of what players do and of their seats.
type playerEvents struct {
	subscription

	// joins hear each player who finishes joining.
	joins handlerList[*PlayerJoinedEvent]
	// aways hear each joined human whose client disconnects.
	aways handlerList[*PlayerAwayEvent]
	// returns hear each away player who reconnects.
	returns handlerList[*PlayerReturnedEvent]
	// leaves hear each player whose seat ends.
	leaves handlerList[*PlayerLeftEvent]
	// rosters hear each player list the host reports.
	rosters handlerList[[]*Connection]
	// spawns hear each living hero that enters play.
	spawns []func(Player, *Pawn)
	// inputs hear each press and release of a watched button.
	inputs handlerList[*InputEvent]
	// restores hear each RestoreHero end.
	restores handlerList[*RestoredEvent]
	// settings hear each setting changed outside the mod.
	settings handlerList[*SettingChangedEvent]
	// languages hear each change of a player's language.
	languages handlerList[*PlayerLanguageChangedEvent]
	// pings answer each ping before anyone sees it.
	pings []func(*PingEvent) *PingResult
}

// OnPlayerJoin registers a handler of each player who joins.
func (e *playerEvents) OnPlayerJoin(handler func(joined *PlayerJoinedEvent)) {
	e.warnLate("OnPlayerJoin", (*StartResult).GetJoins)
	e.joins.add(handler)
}

// OnPlayerAway registers a handler of each player who goes away.
func (e *playerEvents) OnPlayerAway(handler func(away *PlayerAwayEvent)) {
	e.warnLate("OnPlayerAway", (*StartResult).GetJoins)
	e.aways.add(handler)
}

// OnPlayerReturn registers a handler of each away player who returns.
func (e *playerEvents) OnPlayerReturn(handler func(returned *PlayerReturnedEvent)) {
	e.warnLate("OnPlayerReturn", (*StartResult).GetJoins)
	e.returns.add(handler)
}

// OnPlayerLeave registers a handler of each player who leaves.
func (e *playerEvents) OnPlayerLeave(handler func(left *PlayerLeftEvent)) {
	e.warnLate("OnPlayerLeave", (*StartResult).GetJoins)
	e.leaves.add(handler)
}

// OnPlayers registers a handler of each player list.
func (e *playerEvents) OnPlayers(handler func(players []*Connection)) { e.rosters.add(handler) }

// OnSpawn registers a handler of each hero that enters play.
func (e *playerEvents) OnSpawn(handler func(Player, *Pawn)) {
	e.warnLate("OnSpawn", wantsModifier(respawnedEvent))
	e.spawns = append(e.spawns, handler)
}

// OnInput registers a handler of each watched button's press and release.
func (e *playerEvents) OnInput(handler func(p Player, pressed, released uint64)) {
	e.inputs.add(func(event *InputEvent) {
		handler(PlayerOf(event.GetPlayer()), event.GetPressed(), event.GetReleased())
	})
}

// OnRestored registers a handler of each RestoreHero that ends.
func (e *playerEvents) OnRestored(handler func(p Player, err error)) {
	e.restores.add(func(event *RestoredEvent) {
		handler(PlayerOf(event.GetPlayer()), errorOf(event.GetError()))
	})
}

// OnSettingChanged registers a handler of each setting changed outside the mod.
func (e *playerEvents) OnSettingChanged(handler func(p Player, key, value string)) {
	e.settings.add(func(event *SettingChangedEvent) {
		handler(PlayerOf(event.GetPlayer()), event.GetKey(), event.GetValue())
	})
}

// OnPlayerLanguageChanged registers a handler of each change of a language.
func (e *playerEvents) OnPlayerLanguageChanged(handler func(p Player, language string)) {
	e.languages.add(func(event *PlayerLanguageChangedEvent) {
		handler(PlayerOf(event.GetPlayer()), event.GetLanguage())
	})
}

// OnPing registers a handler that answers each ping.
func (e *playerEvents) OnPing(handler func(ping *PingEvent) *PingResult) {
	e.warnLate("OnPing", (*StartResult).GetPings)
	e.pings = append(e.pings, handler)
}

// PlayerJoined runs the join handlers.
func (e *playerEvents) PlayerJoined(event *PlayerJoinedEvent) error { return e.joins.run(event) }

// PlayerAway runs the away handlers.
func (e *playerEvents) PlayerAway(event *PlayerAwayEvent) error { return e.aways.run(event) }

// PlayerReturned runs the return handlers.
func (e *playerEvents) PlayerReturned(event *PlayerReturnedEvent) error { return e.returns.run(event) }

// PlayerLeft runs the leave handlers at once, so the leaving player's hero
// still reads.
func (e *playerEvents) PlayerLeft(event *PlayerLeftEvent) error { return e.leaves.run(event) }

// PlayersChanged runs the player list handlers after the adapter publishes the
// list.
func (e *playerEvents) PlayersChanged(players []*Connection) error { return e.rosters.run(players) }

// Spawn runs the spawn handlers for a spawn the adapter's duplicate filter
// accepted.
func (e *playerEvents) Spawn(player Player, pawn *Pawn) {
	for _, handler := range e.spawns {
		handler(player, pawn)
	}
}

// watchesSpawns reports whether spawn delivery needs the game's modifier event.
func (e *playerEvents) watchesSpawns() bool { return len(e.spawns) != 0 }

// Input runs the input handlers.
func (e *playerEvents) Input(event *InputEvent) error { return e.inputs.run(event) }

// Restored runs the restored handlers.
func (e *playerEvents) Restored(event *RestoredEvent) error { return e.restores.run(event) }

// SettingChanged runs the setting handlers.
func (e *playerEvents) SettingChanged(event *SettingChangedEvent) error { return e.settings.run(event) }

// PlayerLanguageChanged runs the language change handlers.
func (e *playerEvents) PlayerLanguageChanged(event *PlayerLanguageChangedEvent) error {
	return e.languages.run(event)
}

// Ping offers the ping to each ping handler, stopping at the first that
// blocks it; the others add the players they mute its voice line for.
func (e *playerEvents) Ping(event *PingEvent) (*PingResult, error) {
	// Keep the first occurrence of each muted slot in callback order.
	var muteVoice []int32
	muted := map[int32]struct{}{}

	// A block stops delivery; other results add their muted recipients.
	for _, handler := range e.pings {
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

	// Preserve the ordered recipient union in the reply.
	return &PingResult{MuteVoice: muteVoice}, nil
}

// combatEvents holds the handlers of hits, abilities and projectiles.
type combatEvents struct {
	subscription

	// damages answer each hit before it lands.
	damages []func(*DamageEvent) *DamageResult
	// damageds hear each hit that landed.
	damageds handlerList[*DamagedEvent]
	// kills hear each hit that killed a hero or a unit.
	kills handlerList[*KillEvent]
	// casts hear each ability the game executed.
	casts handlerList[*AbilityCastEvent]
	// heals hear each heal.
	heals handlerList[*HealEvent]
	// levels hear each level a hero reaches.
	levels handlerList[*LevelEvent]
	// melees hear each melee swing.
	melees handlerList[*MeleeEvent]
	// parries hear each parry that caught a swing.
	parries handlerList[*ParryEvent]
	// modifiers hear the game's modifier events, by the event's name.
	modifiers map[string]handlerList[*ModifierFiredEvent]
	// launches hear each watched projectile's first frame.
	launches handlerList[*LaunchEvent]
	// impacts hear each strike of a watched projectile.
	impacts handlerList[*ImpactEvent]
	// landings hear each hero that lands under QuakeWorld movement.
	landings handlerList[*LandedEvent]
}

// OnDamage registers a handler that answers each hit before it lands.
func (e *combatEvents) OnDamage(handler func(hit *DamageEvent) *DamageResult) {
	e.warnLate("OnDamage", (*StartResult).GetDamage)
	e.damages = append(e.damages, handler)
}

// OnDamaged registers a handler of each hit that landed.
func (e *combatEvents) OnDamaged(handler func(hit *DamagedEvent)) {
	e.warnLate("OnDamaged", (*StartResult).GetDamaged)
	e.damageds.add(handler)
}

// OnKill registers a handler of each kill.
func (e *combatEvents) OnKill(handler func(kill *KillEvent)) {
	e.warnLate("OnKill", (*StartResult).GetKills)
	e.kills.add(handler)
}

// OnAbilityCast registers a handler of each ability cast.
func (e *combatEvents) OnAbilityCast(handler func(cast *AbilityCastEvent)) {
	e.warnLate("OnAbilityCast", (*StartResult).GetCasts)
	e.casts.add(handler)
}

// OnHeal registers a handler of each heal.
func (e *combatEvents) OnHeal(handler func(heal *HealEvent)) {
	e.warnLate("OnHeal", (*StartResult).GetHeals)
	e.heals.add(handler)
}

// OnLevelChange registers a handler of each level a hero reaches.
func (e *combatEvents) OnLevelChange(handler func(change *LevelEvent)) {
	e.warnLate("OnLevelChange", (*StartResult).GetLevels)
	e.levels.add(handler)
}

// OnMelee registers a handler of each melee swing.
func (e *combatEvents) OnMelee(handler func(swing *MeleeEvent)) {
	e.warnLate("OnMelee", (*StartResult).GetMelees)
	e.melees.add(handler)
}

// OnParry registers a handler of each parry.
func (e *combatEvents) OnParry(handler func(parry *ParryEvent)) {
	e.warnLate("OnParry", (*StartResult).GetParries)
	e.parries.add(handler)
}

// OnModifierEvent registers a handler of the game's modifier event of a name.
func (e *combatEvents) OnModifierEvent(name string, handler func(event *ModifierFiredEvent)) {
	e.warnLate("OnModifierEvent", wantsModifier(name))
	if e.modifiers == nil {
		e.modifiers = map[string]handlerList[*ModifierFiredEvent]{}
	}
	e.modifiers[name] = append(e.modifiers[name], handler)
}

// OnLaunch registers a handler of each watched projectile's launch.
func (e *combatEvents) OnLaunch(handler func(projectile *LaunchEvent)) { e.launches.add(handler) }

// OnImpact registers a handler of each watched projectile's impact.
func (e *combatEvents) OnImpact(handler func(impact *ImpactEvent)) { e.impacts.add(handler) }

// OnLanded registers a handler of each landing under QuakeWorld movement.
func (e *combatEvents) OnLanded(handler func(landing *LandedEvent)) { e.landings.add(handler) }

// Damage chains the hit's amount through the damage handlers, stopping at the
// first that blocks it.
func (e *combatEvents) Damage(event *DamageEvent) (*DamageResult, error) {
	// Carry changes in a copy so the incoming event remains unchanged.
	hit := event.CloneVT()

	// Offer the current amount to each handler until one blocks the hit.
	for _, handler := range e.damages {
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

// Damaged runs the damaged handlers.
func (e *combatEvents) Damaged(event *DamagedEvent) error { return e.damageds.run(event) }

// Killed runs the kill handlers.
func (e *combatEvents) Killed(event *KillEvent) error { return e.kills.run(event) }

// AbilityCast runs the cast handlers.
func (e *combatEvents) AbilityCast(event *AbilityCastEvent) error { return e.casts.run(event) }

// Healed runs the heal handlers.
func (e *combatEvents) Healed(event *HealEvent) error { return e.heals.run(event) }

// LevelChanged runs the level handlers.
func (e *combatEvents) LevelChanged(event *LevelEvent) error { return e.levels.run(event) }

// Melee runs the melee handlers.
func (e *combatEvents) Melee(event *MeleeEvent) error { return e.melees.run(event) }

// Parried runs the parry handlers.
func (e *combatEvents) Parried(event *ParryEvent) error { return e.parries.run(event) }

// ModifierFired runs the handlers of the event's name.
func (e *combatEvents) ModifierFired(event *ModifierFiredEvent) error {
	return e.modifiers[event.GetName()].run(event)
}

// Launch runs the launch handlers.
func (e *combatEvents) Launch(event *LaunchEvent) error { return e.launches.run(event) }

// Impact runs the impact handlers.
func (e *combatEvents) Impact(event *ImpactEvent) error { return e.impacts.run(event) }

// Landed runs the landing handlers.
func (e *combatEvents) Landed(event *LandedEvent) error { return e.landings.run(event) }

// uiEvents holds the handlers of what players do in the mod's interface. Each
// event arrives as a client's command does, so its handlers run in the next
// frame.
type uiEvents struct {
	// presses hear each press on a button or a layout.
	presses handlerList[*UiPressEvent]
	// changes hear each change to an input.
	changes handlerList[*UiInputEvent]
	// documents hear the end of each document submission.
	documents handlerList[*UiDocumentEvent]
	// actions hear each phase of a followed game action.
	actions handlerList[*UiActionEvent]
	// overlays hear each stock overlay that takes or gives back the input.
	overlays handlerList[*UiOverlayEvent]
	// placements hear each placement of a followed interface.
	placements handlerList[*UiPlacementEvent]
	// windows hear each run of a list's rows a screen asks for.
	windows handlerList[*UiWindowEvent]
}

// OnUiPress registers a handler of each press.
func (e *uiEvents) OnUiPress(handler func(event *UiPressEvent)) { e.presses.add(handler) }

// OnUiInput registers a handler of each change to an input.
func (e *uiEvents) OnUiInput(handler func(event *UiInputEvent)) { e.changes.add(handler) }

// OnUiDocument registers a handler of each document submission's end.
func (e *uiEvents) OnUiDocument(handler func(event *UiDocumentEvent)) { e.documents.add(handler) }

// OnUiAction registers a handler of each phase of a followed game action.
func (e *uiEvents) OnUiAction(handler func(event *UiActionEvent)) { e.actions.add(handler) }

// OnUiOverlay registers a handler of each stock overlay that takes or gives
// back the input.
func (e *uiEvents) OnUiOverlay(handler func(event *UiOverlayEvent)) { e.overlays.add(handler) }

// OnUiPlacement registers a handler of each placement of a followed interface.
func (e *uiEvents) OnUiPlacement(handler func(event *UiPlacementEvent)) { e.placements.add(handler) }

// OnUiWindow registers a handler of each run of a list's rows a screen asks for.
func (e *uiEvents) OnUiWindow(handler func(event *UiWindowEvent)) { e.windows.add(handler) }

// UiPress runs the press handlers in the next frame.
func (e *uiEvents) UiPress(event *UiPressEvent) error { return e.presses.runNextFrame(event) }

// UiInput runs the input handlers in the next frame.
func (e *uiEvents) UiInput(event *UiInputEvent) error { return e.changes.runNextFrame(event) }

// UiDocument runs the document handlers in the next frame.
func (e *uiEvents) UiDocument(event *UiDocumentEvent) error { return e.documents.runNextFrame(event) }

// UiAction runs the game action handlers in the next frame.
func (e *uiEvents) UiAction(event *UiActionEvent) error { return e.actions.runNextFrame(event) }

// UiOverlay runs the overlay handlers in the next frame.
func (e *uiEvents) UiOverlay(event *UiOverlayEvent) error { return e.overlays.runNextFrame(event) }

// UiPlacement runs the placement handlers in the next frame.
func (e *uiEvents) UiPlacement(event *UiPlacementEvent) error {
	return e.placements.runNextFrame(event)
}

// UiWindow runs the window handlers in the next frame.
func (e *uiEvents) UiWindow(event *UiWindowEvent) error { return e.windows.runNextFrame(event) }
