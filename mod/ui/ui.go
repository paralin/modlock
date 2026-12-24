// Package ui draws each player's interface from a tree of elements, as struct
// literals:
//
//	ui.Show(p, ui.Panel{
//		Style: ui.Style{Flow: ui.Down},
//		Children: ui.Nodes{
//			ui.Label{Text: "Round 2"},
//			ui.Button{OnPress: ready, Children: ui.Text("Ready")},
//		},
//	})
//
// Each Show lays the tree out as flat nodes whose ids stay with their place in
// the tree, and sends the player only the nodes that changed since the screen
// they hold. Importing the package registers its handlers for presses, input
// changes, the frame clock and the player list with package mod.
package ui

import "github.com/paralin/modlock/mod"

// Node is anything an element may hold: an element, Text, Nodes, a Fragment
// or a component. A component is any other type whose Render returns the
// nodes that stand for it; an element's Render returns the element itself. A
// nil Node holds nothing.
type Node interface {
	// Render returns the nodes that stand for this one.
	Render() Node
}

// Text is a label of plain text.
type Text string

// Render returns the text itself.
func (t Text) Render() Node {
	return t
}

// Nodes is a list of children. A child with a Key keeps its node while the
// list around it changes; the rest keep theirs by index.
type Nodes []Node

// Render returns the list itself.
func (n Nodes) Render() Node {
	return n
}

// Fragment groups children without a panel of its own, and keys a component
// in a list: ui.Fragment{Key: id, Children: Row{...}}.
type Fragment struct {
	// Key keeps the fragment's nodes in a list while the list changes.
	Key string
	// Children are the nodes the fragment holds.
	Children Node
}

// Render returns the fragment's children.
func (f Fragment) Render() Node {
	return f.Children
}

// key returns the fragment's key.
func (f Fragment) key() string {
	return f.Key
}

// keyed is a node that may carry a key in a list.
type keyed interface {
	// key returns the node's key, or "" for none.
	key() string
}

// init registers the library's handlers with package mod. Its frame handler
// runs before a mod's own, since a package's init runs before its importer's.
func init() {
	// Advance the game clock before the mod handles a frame.
	mod.OnFrame(func(f *mod.FrameEvent) { lib.tick(f.GetTimeSeconds()) })

	// Route interface input to the library instance.
	mod.OnUiPress(lib.press)
	mod.OnUiInput(lib.change)
	mod.OnUiAction(lib.act)
	mod.OnUiOverlay(lib.overlaid)
	mod.OnUiPlacement(lib.placed)
	mod.OnUiWindow(lib.windowed)

	// Follow connection replacement and renderer return separately.
	mod.OnPlayers(lib.forget)
	mod.OnPlayerReturn(lib.returned)
}
