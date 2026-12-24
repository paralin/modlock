package ui

import (
	"maps"
	"slices"

	"github.com/paralin/modlock/mod"
	uipb "github.com/paralin/modlock/src/wasm/ui"
)

// bindings encodes a layout's bindings in the panels' order, so a redraw sends
// the same node, and keeps each press's handler under the layout's id.
func (l *layout) bindings(id string, bindings map[string]Binding) []*uipb.Binding {
	// Encode each panel's binding.
	var encoded []*uipb.Binding
	bound := map[string]func(p mod.Player){}
	for _, panel := range slices.Sorted(maps.Keys(bindings)) {
		binding := bindings[panel]
		w := wireBinding(&binding)
		w.Panel = panel
		encoded = append(encoded, w)
		if binding.OnPress != nil {
			bound[panel] = binding.OnPress
		}
	}

	// Record the presses, if any binding takes one.
	if len(bound) != 0 {
		l.record(id, handlers{bound: bound})
	}
	return encoded
}
