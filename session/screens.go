package session

import (
	"maps"
	"math/rand/v2"
	"slices"
	"sync"

	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm/ui"
)

// noSlot is the local player's slot while they are not in the server.
const noSlot = -1

// Screens keeps what the mods show each player on a server, following the
// host's events. It serves the local player's screen to a Relay, and any
// player's screen to a host that streams it to a guest.
type Screens struct {
	// account is the local player's Steam ID, or zero to take the first
	// person who joins.
	account uint64

	// mu guards the fields below.
	mu sync.Mutex
	// slot is the local player's slot, or noSlot while they are not in the
	// server.
	slot int32
	// players holds each joined person's join, by slot.
	players map[int32]*control.PlayerJoined
	// trees holds each mod's tree, per slot.
	trees map[int32]trees
	// paused is whether the game is paused, which every screen carries.
	paused bool
	// changed fires whenever any player's screen changes.
	changed signal
}

// NewScreens returns screens whose local player has the Steam ID account.
func NewScreens(account uint64) *Screens {
	return &Screens{
		account: account,
		slot:    noSlot,
		players: make(map[int32]*control.PlayerJoined),
		trees:   make(map[int32]trees),
		changed: newSignal(),
	}
}

// Handle follows one host event: a join that binds a person's slot, a leave
// that frees it, a mod's change to a player's interface, a mod's start, or the
// game pausing or resuming.
func (s *Screens) Handle(event *control.HostEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case event.GetJoined() != nil:
		s.join(event.GetJoined())
	case event.GetLeft() != nil:
		s.leave(event.GetLeft().GetSlot())
	case event.GetUi() != nil:
		update := event.GetUi()
		mods := s.trees[update.GetSlot()]
		if mods == nil {
			mods = make(trees)
			s.trees[update.GetSlot()] = mods
		}
		mods.apply(update.GetMod(), update.GetChange())
	case event.GetStarted() != nil:
		// The mod's new run draws on every screen that held its last one.
		for _, mods := range s.trees {
			if tree := mods[event.GetStarted().GetMod()]; tree != nil {
				tree.run++
			}
		}
	case event.GetPaused() != nil && event.GetPaused().GetPaused() != s.paused:
		s.paused = event.GetPaused().GetPaused()
	default:
		return
	}
	s.changed.notify()
}

// join binds a person to their slot, and the local player to theirs. Callers
// hold mu.
func (s *Screens) join(joined *control.PlayerJoined) {
	// A bot is no one, so it only frees the slot.
	person, slot := joined.GetSteamId(), joined.GetSlot()
	if person == 0 {
		s.leave(slot)
		return
	}

	// Record the person, who replaces whoever held the slot, and follow the
	// local player, who left when someone else took their slot.
	s.players[slot] = joined
	switch {
	case person == s.account || s.account == 0 && s.slot == noSlot:
		s.slot = slot
	case slot == s.slot:
		s.slot = noSlot
	}
}

// leave frees slot, and the local player's slot when it is theirs. Callers
// hold mu.
func (s *Screens) leave(slot int32) {
	delete(s.players, slot)
	if slot == s.slot {
		s.slot = noSlot
	}
}

// Screen returns the local player's screen and a channel that closes when it
// may have changed.
func (s *Screens) Screen() (*ui.Screen, <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.trees[s.slot].screen(s.paused), s.changed
}

// Player returns the screen of the person with the Steam ID account, whether
// they are in the server, and a channel that closes when either may have
// changed. The screen is empty while they are not in the server.
func (s *Screens) Player(account uint64) (*ui.Screen, bool, <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for slot, joined := range s.players {
		if joined.GetSteamId() == account {
			return s.trees[slot].screen(s.paused), true, s.changed
		}
	}
	return trees(nil).screen(s.paused), false, s.changed
}

// Snapshot returns the events that bring new Screens to this one's state:
// each person's join, then each tree as a reset change, then the pause while
// the game is paused.
func (s *Screens) Snapshot() []*control.HostEvent {
	// Join each person, in slot order.
	s.mu.Lock()
	defer s.mu.Unlock()
	var events []*control.HostEvent
	for _, slot := range slices.Sorted(maps.Keys(s.players)) {
		events = append(events, &control.HostEvent{Body: &control.HostEvent_Joined{Joined: s.players[slot]}})
	}

	// Send every tree whole.
	for _, slot := range slices.Sorted(maps.Keys(s.trees)) {
		for _, tree := range s.trees[slot].screen(false).GetTrees() {
			events = append(events, uiEvent(tree.GetMod(), slot, wholeTree(tree)))
		}
	}

	// Pause last, while the game is paused.
	if s.paused {
		paused := &control.GamePaused{Paused: true}
		events = append(events, &control.HostEvent{Body: &control.HostEvent_Paused{Paused: paused}})
	}
	return events
}

// uiEvent returns the event of a change to mod's tree on slot's screen.
func uiEvent(mod string, slot int32, change *ui.Change) *control.HostEvent {
	update := &control.UiChanged{Mod: mod, Slot: slot, Change: change}
	return &control.HostEvent{Body: &control.HostEvent_Ui{Ui: update}}
}

// wholeTree returns the reset change that sends tree whole, in its lifetime
// and run.
func wholeTree(tree *ui.Tree) *ui.Change {
	return &ui.Change{Reset_: true, Set: tree.GetNodes(), Generation: tree.GetGeneration(), Run: tree.GetRun()}
}

// trees holds one player's mod trees, retaining cleared lifetimes so the next
// redraw cannot reuse a layout from before the clear.
type trees map[string]*tree

// tree keeps a mod's current nodes and the lifetime of their panels.
type tree struct {
	// nodes holds the current nodes by id, empty while the mod hides its UI.
	nodes map[string]*ui.Node
	// generation changes on a clear and travels with subsequent redraws.
	generation uint64
	// run changes when the mod starts again and travels like generation.
	run uint64
}

// apply applies change to mod's tree.
func (t trees) apply(mod string, change *ui.Change) {
	// Take the change's lifetime and run, or start a new lifetime on a clear.
	current := t[mod]
	if current == nil {
		current = &tree{generation: newGeneration(), run: newGeneration()}
		t[mod] = current
	}
	if change.GetGeneration() != 0 {
		current.generation = change.GetGeneration()
	} else if change.GetReset_() && len(change.GetSet()) == 0 {
		current.generation++
	}
	if change.GetRun() != 0 {
		current.run = change.GetRun()
	}

	// Start the nodes over on a reset, then set and remove the changed ones.
	if current.nodes == nil || change.GetReset_() {
		current.nodes = make(map[string]*ui.Node)
	}
	for _, node := range change.GetSet() {
		current.nodes[node.GetId()] = node
	}
	for _, id := range change.GetRemoved() {
		delete(current.nodes, id)
	}
}

// newGeneration gives a new screen owner a nonzero lifetime or run that does
// not restart at the same counter after its process or session restarts.
func newGeneration() uint64 {
	for {
		if generation := rand.Uint64(); generation != 0 {
			return generation
		}
	}
}

// screen returns the trees as a screen marked with paused, in a stable order.
// The nodes are shared, so callers do not change them.
func (t trees) screen(paused bool) *ui.Screen {
	screen := &ui.Screen{Paused: paused}
	for _, mod := range slices.Sorted(maps.Keys(t)) {
		current := t[mod]
		if len(current.nodes) == 0 {
			continue
		}
		tree := &ui.Tree{Mod: mod, Generation: current.generation, Run: current.run, Nodes: make([]*ui.Node, 0, len(current.nodes))}
		for _, id := range slices.Sorted(maps.Keys(current.nodes)) {
			tree.Nodes = append(tree.Nodes, current.nodes[id])
		}
		screen.Trees = append(screen.Trees, tree)
	}
	return screen
}

// signal is a broadcast channel replaced on each notify, so readers watching
// the previous channel wake once and observe the next state.
type signal chan struct{}

// newSignal returns an open broadcast signal channel.
func newSignal() signal {
	return make(signal)
}

// notify closes the current signal and replaces it with a fresh open one.
// Callers must hold the mutex that guards the signal field.
func (s *signal) notify() {
	close(*s)
	*s = make(signal)
}
