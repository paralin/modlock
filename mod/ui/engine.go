package ui

import (
	"github.com/paralin/modlock/mod"
	uipb "github.com/paralin/modlock/src/wasm/ui"
)

// view is what the mod shows one player: its interface and its notices.
type view struct {
	// player is whom the view is for.
	player mod.Player
	// root is the mod's interface.
	root Node
	// hud lists the parts of the game's HUD to hide.
	hud []uipb.HudPart
	// cursor is true while the mod frees the player's mouse cursor.
	cursor bool
	// asks counts the mod's calls that freed the cursor.
	asks uint32
	// routes holds each route's name and value as JSON, in the order added.
	routes []route
	// cues are the last sounds played, which the renderer plays once each.
	cues []*uipb.Cue
	// timelines are the timelines the mod plays, in the order first played.
	timelines []*uipb.Timeline
	// bar takes clicks on the game's ability bar, while the mod asks for them.
	bar func(p mod.Player, slot int)
	// actions takes each phase of the game actions the mod follows.
	actions map[mod.GameAction]func(p mod.Player, phase mod.ActionPhase)
	// overlay takes each stock overlay that takes or gives back the input,
	// while the mod follows them.
	overlay func(p mod.Player, overlay mod.Overlay)
	// placement takes each report of where the player's screen places the
	// interface, while the mod follows placement.
	placement func(p mod.Player, placement Placement)
	// hudFrame is true while the interface is drawn in the HUD's frame.
	hudFrame bool
	// overShop is true while the interface stays up over the stock shop.
	overShop bool
	// display is the abilities shown on Tab's rows and the ability bar.
	display []AbilityRow
	// minimapMarkers are custom markers on the game's minimap.
	minimapMarkers []MinimapMarker
	// minimapBounds overrides world bounds for minimap projection.
	minimapBounds *MinimapBounds
	// topBarDisplay customizes top-bar portraits and badges.
	topBarDisplay []TopBarRow
	// unsecuredSouls overrides the unsecured-souls readout when non-nil.
	unsecuredSouls *int32
	// itemDisplay overrides base items' icons, names and descriptions.
	itemDisplay []ItemOverride
	// notices are the toasts showing, oldest first.
	notices []notice
	// windows holds the window the player's screen shows of each list, by
	// the list's node id.
	windows map[string]listWindow
}

// route is one value a view sends its layouts under a name.
type route struct {
	// name is the route's name.
	name string
	// data is the route's value as JSON.
	data string
}

// library holds the interface library's state: what the mod shows each
// player, the screens they hold, and the clock and counters they share.
type library struct {
	// views holds what the mod shows each player, by slot.
	views map[int32]*view
	// retained keeps the screens accepted by the host.
	retained retained
	// generations holds each slot's connection generation from the last
	// player list, to drop a view when another player takes the slot.
	generations map[int32]uint32
	// now is the game clock at the last frame, in seconds.
	now float64
	// nextNotice numbers the next notice.
	nextNotice int
	// nextCue numbers the next sound, so the renderer plays each once.
	nextCue uint32
	// nextRun numbers the next timeline run, so each play is a new run.
	nextRun uint32
	// sheets lists the mod's style sheets, in the order the mod added them.
	sheets []string
}

// lib is the library's state for the mod.
var lib = newLibrary(send)

// newLibrary returns a library that shows nobody anything yet and sends each
// player's changes through send.
func newLibrary(send func(p mod.Player, change *uipb.Change) bool) *library {
	return &library{
		views:       map[int32]*view{},
		retained:    retained{send: send, screens: map[int32]*screen{}},
		generations: map[int32]uint32{},
		nextCue:     1,
		nextRun:     1,
	}
}

// viewOf returns what the mod shows player, made empty on first use.
func (l *library) viewOf(p mod.Player) *view {
	v := l.views[p.Slot()]
	if v == nil {
		v = &view{player: p}
		l.views[p.Slot()] = v
	}
	return v
}

// update applies change to what the mod shows player, then redraws it.
func (l *library) update(p mod.Player, change func(v *view)) bool {
	v := l.viewOf(p)
	change(v)
	return l.draw(v)
}

// draw sends the player what changed in their view.
func (l *library) draw(v *view) bool {
	return l.retained.draw(v, l.sheets)
}

// send asks the host to apply change to the player.
func send(p mod.Player, change *uipb.Change) bool {
	return mod.ApplyUi(p, change) == nil
}

// press runs the handler of the button or bound panel the player pressed.
func (l *library) press(event *mod.UiPressEvent) {
	// A click on the game's ability bar names its slot, which no button's id
	// does.
	p, node := mod.PlayerOf(event.GetPlayer()), event.GetNode()
	if slot, ok := abilitySlot(node); ok {
		if v := l.views[p.Slot()]; v != nil && v.bar != nil {
			v.bar(p, slot)
		}
		return
	}

	// A layout's press names its bound panel; a button's names none.
	callbacks := l.retained.lookup(p.Slot(), node)
	h := callbacks.press
	if action := event.GetAction(); action != "" {
		h = callbacks.bound[action]
	}
	if h != nil {
		h(p)
	}
}

// change runs the handler of the input the player changed, with its value as
// the host checked it.
func (l *library) change(event *mod.UiInputEvent) {
	// Find the input's handlers on the screen the player holds.
	p := mod.PlayerOf(event.GetPlayer())
	h := l.retained.lookup(p.Slot(), event.GetNode())

	// Each value goes to the handler of its type.
	switch value := event.GetValue().(type) {
	case *mod.UiInputEventText:
		if h.text != nil {
			h.text(p, value.Text)
		}
	case *mod.UiInputEventNumber:
		if h.number != nil {
			h.number(p, value.Number)
		}
	case *mod.UiInputEventOn:
		if h.on != nil {
			h.on(p, value.On)
		}
	case *mod.UiInputEventChoice:
		if h.choice != nil {
			h.choice(p, int(value.Choice))
		}
	case *mod.UiInputEventWheel:
		if h.wheel != nil {
			h.wheel(p, value.Wheel)
		}
	case *mod.UiInputEventRange:
		if h.hold != nil {
			h.hold(p, value.Range)
		}
	case *mod.UiInputEventRow:
		if h.row != nil {
			h.row(p, value.Row)
		}
	}
}

// returned sends a returning player their whole interface, which their client
// lost while they were away.
func (l *library) returned(event *mod.PlayerReturnedEvent) {
	slot := event.GetConnection().GetPlayer()
	if v := l.views[slot]; v != nil {
		l.retained.invalidate(slot)
		v.windows = nil
		l.draw(v)
	}
}

// forget drops the view and screen of each slot whose player left or was
// replaced, so a new player in the slot starts with nothing shown.
func (l *library) forget(players []*mod.Connection) {
	// Find each slot whose connection is gone or new.
	current := make(map[int32]uint32, len(players))
	for _, c := range players {
		current[c.GetPlayer()] = c.GetGeneration()
	}
	for slot, generation := range l.generations {
		if seen, ok := current[slot]; !ok || seen != generation {
			delete(l.views, slot)
			l.retained.invalidate(slot)
		}
	}
	l.generations = current
}

// retained keeps only screens whose encoding the host accepted.
// A refused reset discards retention so a later draw starts with a full screen.
type retained struct {
	// send applies a change to a player's screen, and reports whether the host
	// accepted it.
	send func(p mod.Player, change *uipb.Change) bool
	// screens holds the last accepted screen per slot.
	screens map[int32]*screen
}

// invalidate forgets a slot's screen without changing its requested view.
func (r *retained) invalidate(slot int32) {
	delete(r.screens, slot)
}

// lookup returns a retained node's callbacks, or empty callbacks.
func (r *retained) lookup(slot int32, node string) handlers {
	if s := r.screens[slot]; s != nil {
		return s.handlers[node]
	}
	return handlers{}
}

// hasList reports whether the host accepted a list with this id.
func (r *retained) hasList(slot int32, id string) bool {
	s := r.screens[slot]
	return s != nil && s.nodes[id].GetKind() == uipb.Kind_KIND_LIST
}

// draw sends what changed in the player's interface and notices.
func (r *retained) draw(v *view, sheets []string) bool {
	// Render the player's view and any notices against the last screen sent.
	root := Nodes{v.root, nil}
	if len(v.notices) != 0 {
		root[1] = notices(v.notices)
	}
	slot := v.player.Slot()
	previous := r.screens[slot]
	display := displayRows(v.player, v.display)
	next := render(previous, v, root, display, sheets)

	// Send the change; a failed send means the player may have left, so send
	// the screen whole, and forget the screen when that fails too.
	if change := diff(previous, next); change != nil && !r.send(v.player, change) {
		next = render(nil, v, root, display, sheets)
		if !r.send(v.player, diff(nil, next)) {
			delete(r.screens, slot)
			return false
		}
	}

	// Keep the screen the player now holds.
	r.screens[slot] = next
	forgetWindows(v, next)
	return true
}
