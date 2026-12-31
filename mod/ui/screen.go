package ui

import (
	"maps"
	"slices"
	"strconv"

	"github.com/paralin/modlock/mod"
	uipb "github.com/paralin/modlock/src/wasm/ui"
)

// screen is what one player's interface holds, as the host last accepted it.
type screen struct {
	// nodes maps each node's id to its encoding, to find what changed.
	nodes map[string]*uipb.Node
	// order lists the nodes in the order laid out, children before parents.
	order []*uipb.Node
	// ids maps each element's place in the tree to its node's id. A place is
	// its parent's place, then "/" for the children, ",index" or ",=key" in a
	// list, and ">" for what a component rendered.
	ids map[string]string
	// handlers maps each button's and input's id to its handlers.
	handlers map[string]handlers
	// next numbers the next new node, so an id is never reused.
	next int
}

// handlers are the handlers of one button or input; each is nil when unset.
type handlers struct {
	// press runs when the player presses a button.
	press func(p mod.Player)
	// text runs when the player types in an entry.
	text func(p mod.Player, text string)
	// number runs when the player drags a slider.
	number func(p mod.Player, value float32)
	// on runs when the player checks a toggle.
	on func(p mod.Player, on bool)
	// choice runs when the player picks an option.
	choice func(p mod.Player, index int)
	// wheel runs when the player turns the wheel over a slider.
	wheel func(p mod.Player, wheel *mod.Wheel)
	// hold runs as the player grabs, lets go of or loses a range's handle.
	hold func(p mod.Player, event *mod.RangeEvent)
	// row runs when the player chooses a list's row, with its key.
	row func(p mod.Player, key string)
	// bound runs a layout's bound panel's press, by the panel's id.
	bound map[string]func(p mod.Player)
}

// newScreen returns an empty screen that numbers its new nodes from next.
func newScreen(next int) *screen {
	return &screen{
		nodes:    map[string]*uipb.Node{},
		ids:      map[string]string{},
		handlers: map[string]handlers{},
		next:     next,
	}
}

// diff returns the change from previous to next, or nil when nothing changed.
func diff(previous *screen, next *screen) *uipb.Change {
	// Send each node whose encoding changed, and remove each node gone.
	var set []*uipb.Node
	for _, n := range next.order {
		if previous == nil || !previous.nodes[n.Id].EqualVT(n) {
			set = append(set, n)
		}
	}
	var removed []string
	if previous != nil {
		for _, n := range previous.order {
			if _, ok := next.nodes[n.Id]; !ok {
				removed = append(removed, n.Id)
			}
		}
	}
	if previous != nil && len(set) == 0 && len(removed) == 0 {
		return nil
	}
	return &uipb.Change{Reset_: previous == nil, Set: set, Removed: removed}
}

// builder lays a tree of elements out as one screen.
type builder struct {
	// previous is the screen the player holds, whose ids the new one keeps.
	previous *screen
	// screen is the screen being laid out.
	screen *screen
	// windows holds the player's windows of each list, by node id.
	windows map[string]listWindow
}

// newBuilder starts a screen that follows previous, or a first one without it.
func newBuilder(previous *screen, windows map[string]listWindow) *builder {
	next := 0
	if previous != nil {
		next = previous.next
	}
	return &builder{previous: previous, screen: newScreen(next), windows: windows}
}

// render lays root out as nodes, keeping the ids of elements that stayed in
// place, beside a node for each route.
func render(previous *screen, v *view, root Node, display []*uipb.AbilityRow, sheets []string) *screen {
	// The root is the full-screen panel the elements hang from, and it lists
	// the parts of the game's HUD to hide, whether the cursor is free, the
	// mod's sheets and its last sounds.
	b := newBuilder(previous, v.windows)
	b.add(&uipb.Node{
		Id:                "",
		Kind:              uipb.Kind_KIND_PANEL,
		Children:          b.place(root, "/", nil),
		HideHud:           slices.Clone(v.hud),
		FreeCursor:        v.cursor,
		FreeCursorAsks:    v.asks,
		Sheets:            slices.Clone(sheets),
		Cues:              slices.Clone(v.cues),
		Timelines:         slices.Clone(v.timelines),
		AbilityBarPresses: v.bar != nil,
		GameActions:       slices.Sorted(maps.Keys(v.actions)),
		FollowsOverlay:    v.overlay != nil,
		FollowsPlacement:  v.placement != nil,
		Frame:             frame(v.hudFrame),
		OverShop:          v.overShop,
		AbilityDisplay:    display,
		MinimapMarkers:    wireMinimapMarkers(v.minimapMarkers),
		MinimapBounds:     wireMinimapBounds(v.minimapBounds),
		TopBarDisplay:     wireTopBarRows(v.topBarDisplay),
		UnsecuredSouls:    v.unsecuredSouls,
		ItemDisplay:       wireItemOverrides(v.itemDisplay),
	})

	// A route's id holds a colon, which no element's id does.
	for _, r := range v.routes {
		b.add(&uipb.Node{Id: "route:" + r.name, Kind: uipb.Kind_KIND_ROUTE, Route: r.name, Data: r.data})
	}
	return b.screen
}

// frame returns the frame a root is drawn in.
func frame(hud bool) uipb.Frame {
	if hud {
		return uipb.Frame_FRAME_HUD
	}
	return uipb.Frame_FRAME_SCREEN
}

// record keeps the handlers of the node with id.
func (b *builder) record(id string, h handlers) {
	b.screen.handlers[id] = h
}

// window returns the window the player's screen asked for of the list with id,
// or the one a list first shows.
func (b *builder) window(id string) listWindow {
	if w, ok := b.windows[id]; ok {
		return w
	}
	return defaultWindow
}

// add puts a laid out node on the screen.
func (b *builder) add(n *uipb.Node) {
	b.screen.nodes[n.Id] = n
	b.screen.order = append(b.screen.order, n)
}

// id returns the node id for the element at place.
func (b *builder) id(place string) string {
	// Keep the id the place had on the screen the player holds.
	found, ok := "", false
	if b.previous != nil {
		found, ok = b.previous.ids[place]
	}
	if !ok {
		found = strconv.FormatInt(int64(b.screen.next), 36)
		b.screen.next++
	}
	b.screen.ids[place] = found
	return found
}

// place lays out child at place at and appends its nodes' ids to ids.
func (b *builder) place(child Node, at string, ids []string) []string {
	switch c := child.(type) {
	case nil:
		return ids
	case Nodes:
		// A keyed child keeps its place by key, the rest by index.
		for i, item := range c {
			where := at + "," + strconv.Itoa(i)
			if k, ok := item.(keyed); ok && k.key() != "" {
				where = at + ",=" + k.key()
			}
			ids = b.place(item, where, ids)
		}
		return ids
	case Text:
		n := &uipb.Node{Id: b.id(at), Kind: uipb.Kind_KIND_LABEL, Text: string(c)}
		b.add(n)
		return append(ids, n.Id)
	case element:
		n := &uipb.Node{Id: b.id(at)}
		c.draw(b, n, at)
		b.add(n)
		return append(ids, n.Id)
	}

	// A component's nodes hang under its place.
	return b.place(child.Render(), at+">", ids)
}
