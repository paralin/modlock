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
	subscriptions

	// spawns holds hero-spawn callbacks in registration order.
	spawns []func(Player, *Pawn)
	// commands maps each registered command name to its handler.
	commands map[string]func(Player, string)
	// services maps each service the mod serves to its handler.
	services map[string]Service
	// rosterWatches holds the player list callbacks.
	rosterWatches callbacks[[]*Connection]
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
	r.warnLate("OnSpawn", func(a *StartResult) bool { return slices.Contains(a.GetModifierEvents(), respawnedEvent) })
	r.spawns = append(r.spawns, handler)
}

// Spawn delivers a spawn accepted by the adapter's duplicate filter.
func (r *Registry) Spawn(player Player, pawn *Pawn) {
	for _, handler := range r.spawns {
		handler(player, pawn)
	}
}

// OnPlayers registers a player list handler.
func (r *Registry) OnPlayers(handler func(players []*Connection)) { r.rosterWatches.add(handler) }

// Start runs the start handlers and asks for the events the mod handles.
func (r *Registry) Start(event *StartEvent) (*StartResult, error) {
	for _, handler := range r.start {
		handler(event.GetArgs())
	}

	// Ask for what the handlers, those a start handler adds included, need.
	result := r.wanted()
	result.ModifierEvents = r.modifierEvents()
	r.asked = result
	return result, nil
}

// modifierEvents names the modifier events the mod's handlers watch.
func (r *Registry) modifierEvents() []string {
	// Add the spawn event when only spawn handlers need it.
	names := slices.Collect(maps.Keys(r.modifierEvent))
	if _, ok := r.modifierEvent[respawnedEvent]; !ok && r.watchesSpawns() {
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

// PlayersChanged notifies roster watchers after the adapter publishes the list.
func (r *Registry) PlayersChanged(players []*Connection) error { return r.rosterWatches.run(players) }
