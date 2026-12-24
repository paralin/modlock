package ui

import (
	"github.com/paralin/modlock/mod"
	uipb "github.com/paralin/modlock/src/wasm/ui"
)

// listWindow is the rows of a list one player's screen shows: the place of
// the first, how many, and the key of the row with the focus.
type listWindow struct {
	// first is the place of the first row shown.
	first int
	// count is how many rows are shown.
	count int
	// focus is the key of the row with the focus, or "" for none.
	focus string
}

// defaultWindow is what a list shows before the screen asks for a window.
var defaultWindow = listWindow{count: 50}

// maxWindow is the most rows a window holds.
const maxWindow = 256

// fill adds to the list's node n the window of rows the player's screen shows:
// the window moved back to end at the last row, the list's total, the focused
// key with its place while the list holds it, and the selected key only while
// the list holds it.
func (l *layout) fill(n *uipb.Node, rows *Rows) {
	// Read the requested window and ordered rows.
	window, list := l.window(n.Id), n.GetList()
	var order []Row
	var at map[string]int
	if rows != nil {
		order, at = rows.order, rows.at
	}

	// Encode only the visible rows, bounded by maxWindow.
	total := len(order)
	count := min(window.count, maxWindow, total)
	first := min(window.first, total-count)
	list.First, list.Total = uint32(first), uint32(total)
	list.Rows = make([]*uipb.Row, count)
	for i, row := range order[first : first+count] {
		list.Rows[i] = &uipb.Row{Key: row.Key, Fields: row.Fields}
	}

	// Keep focus and selection only where the ordered rows contain them.
	list.Focus = window.focus
	if place, ok := at[window.focus]; ok && window.focus != "" {
		list.FocusAt = new(uint32(place))
	}
	if _, ok := at[list.Selected]; !ok {
		list.Selected = ""
	}
}

// template lays row out as a list's row template: its own nodes, the root
// named "".
func template(row Node) []*uipb.Node {
	return newLayout(nil, nil).template(row)
}

// windowed draws the window of a list a player's screen asks for.
func (l *library) windowed(event *mod.UiWindowEvent) {
	// Keep the window for a list the player's screen holds.
	slot := event.GetPlayer()
	v := l.views[slot]
	if v == nil || !l.retained.hasList(slot, event.GetNode()) {
		return
	}
	if v.windows == nil {
		v.windows = map[string]listWindow{}
	}
	v.windows[event.GetNode()] = listWindow{
		first: int(event.GetFirst()),
		count: min(int(event.GetCount()), maxWindow),
		focus: event.GetFocus(),
	}
	l.draw(v)
}

// forgetWindows drops v's windows of lists s does not hold.
func forgetWindows(v *view, s *screen) {
	for id := range v.windows {
		if s.nodes[id].GetKind() != uipb.Kind_KIND_LIST {
			delete(v.windows, id)
		}
	}
}
