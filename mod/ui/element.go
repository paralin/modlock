package ui

import uipb "github.com/paralin/modlock/src/wasm/ui"

// element is a node the renderer draws: it fills its own node. modlock-gen writes
// each one in elements.gen.go.
type element interface {
	Node
	keyed
	// draw fills n, the element's node at place at, and lays out its children.
	draw(l *layout, n *uipb.Node, at string)
}
