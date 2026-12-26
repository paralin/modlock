package ui

import (
	"testing"

	"github.com/paralin/modlock/mod"
	uipb "github.com/paralin/modlock/src/wasm/ui"
)

// testClient keeps the screen the changes it accepts build, as a player's
// renderer does.
type testClient struct {
	// nodes are the nodes the player sees, by id.
	nodes map[string]*uipb.Node
	// changes are the changes accepted, in order.
	changes []*uipb.Change
	// refuse is how many of the next changes the client refuses.
	refuse int
}

// useLibrary gives the test a library that shows nobody anything yet, and the
// one client all of its players see it on.
func useLibrary(t *testing.T) (*library, *testClient) {
	t.Helper()
	client := &testClient{nodes: map[string]*uipb.Node{}}
	held, heldSend := lib, send
	send = client.apply
	lib = &library{
		views:       map[int32]*view{},
		retained:    retained{screens: map[int32]*screen{}},
		generations: map[int32]uint32{},
		nextCue:     1,
		nextRun:     1,
	}
	t.Cleanup(func() { lib, send = held, heldSend })
	return lib, client
}

// apply takes one change, unless the client refuses it.
func (c *testClient) apply(_ mod.Player, change *uipb.Change) bool {
	if c.refuse > 0 {
		c.refuse--
		return false
	}
	if change.GetReset_() {
		clear(c.nodes)
	}
	for _, id := range change.GetRemoved() {
		delete(c.nodes, id)
	}
	for _, node := range change.GetSet() {
		c.nodes[node.GetId()] = node
	}
	c.changes = append(c.changes, change)
	return true
}

// last returns the last change the client accepted.
func (c *testClient) last() *uipb.Change {
	return c.changes[len(c.changes)-1]
}

// only returns the one node of kind the player sees.
func (c *testClient) only(t *testing.T, kind uipb.Kind) *uipb.Node {
	t.Helper()
	var found *uipb.Node
	for _, node := range c.nodes {
		if node.GetKind() != kind || node.GetId() == "" {
			continue
		}
		if found != nil {
			t.Fatalf("the screen holds more than one %v", kind)
		}
		found = node
	}
	if found == nil {
		t.Fatalf("the screen holds no %v", kind)
	}
	return found
}

// TestDrawSendsWhatChanged sends a first screen whole, then only the nodes that
// changed, and nothing for the same screen.
func TestDrawSendsWhatChanged(t *testing.T) {
	// Show two labels, then change one, and drop it.
	_, client := useLibrary(t)
	p := mod.PlayerOf(0)
	Show(p, Nodes{Text("Round 1"), Text("Ready")})
	if first := client.last(); !first.GetReset_() || len(first.GetSet()) != 3 {
		t.Fatalf("the first screen went as %v", first)
	}
	Show(p, Nodes{Text("Round 2"), Text("Ready")})
	if change := client.last(); change.GetReset_() || len(change.GetSet()) != 1 || change.GetSet()[0].GetText() != "Round 2" {
		t.Fatalf("a changed label went as %v", change)
	}
	sent := len(client.changes)
	if !Show(p, Nodes{Text("Round 2"), Text("Ready")}) || len(client.changes) != sent {
		t.Fatal("the same screen was sent again")
	}
	Show(p, Nodes{Text("Round 2")})
	if change := client.last(); len(change.GetRemoved()) != 1 || len(client.nodes) != 2 {
		t.Fatalf("a dropped label went as %v", change)
	}

	// Hide clears the screen, and the next one goes whole.
	if !Hide(p) || len(client.nodes) != 0 {
		t.Fatalf("a hidden screen still holds %v", client.nodes)
	}
	Show(p, Text("Again"))
	if !client.last().GetReset_() {
		t.Fatal("the screen after a hide went as a change")
	}
}

// TestKeysKeepNodes keeps a keyed element's node as the list around it moves.
func TestKeysKeepNodes(t *testing.T) {
	_, client := useLibrary(t)
	p := mod.PlayerOf(0)
	Show(p, Nodes{Label{Key: "b", Text: "B"}, Fragment{Key: "c", Children: Label{Text: "C"}}})
	Show(p, Nodes{Label{Key: "a", Text: "A"}, Label{Key: "b", Text: "B"}, Fragment{Key: "c", Children: Label{Text: "C"}}})
	for _, node := range client.last().GetSet() {
		if node.GetText() == "B" || node.GetText() == "C" {
			t.Fatalf("a keyed label was sent again: %v", node)
		}
	}
}

// TestRefusedChangeSendsTheScreenWhole sends the whole screen when a change is
// refused, and starts over with the next draw when that is refused too.
func TestRefusedChangeSendsTheScreenWhole(t *testing.T) {
	// Refuse one change.
	l, client := useLibrary(t)
	p := mod.PlayerOf(0)
	Show(p, Text("Round 1"))
	client.refuse = 1
	if !Show(p, Text("Round 2")) || !client.last().GetReset_() || client.only(t, uipb.Kind_KIND_LABEL).GetText() != "Round 2" {
		t.Fatalf("a refused change was followed by %v", client.last())
	}

	// Refuse the whole screen as well, which holds nothing for the player.
	client.refuse = 2
	if Show(p, Text("Round 3")) || l.retained.screens[0] != nil {
		t.Fatal("a refused screen was kept")
	}
	if !Show(p, Text("Round 3")) || !client.last().GetReset_() {
		t.Fatal("the draw after a refused screen went as a change")
	}
}

// TestCallbacksFollowAnUnchangedScreen runs the callback of the last draw, even
// one whose encoding changed nothing, and gives none of them to the next player
// in the slot.
func TestCallbacksFollowAnUnchangedScreen(t *testing.T) {
	// Keep a keyed button while changing only its callback.
	l, client := useLibrary(t)
	p := mod.PlayerOf(9)
	chosen := 0
	Show(p, Button{Key: "keep", Children: Text("Choose"), OnPress: func(mod.Player) { chosen = 1 }})
	Show(p, Button{Key: "keep", Children: Text("Choose"), OnPress: func(mod.Player) { chosen = 2 }})
	if len(client.changes) != 1 {
		t.Fatal("a callback change altered the encoding")
	}
	press := &mod.UiPressEvent{Player: 9, Node: client.only(t, uipb.Kind_KIND_BUTTON).GetId()}
	l.press(press)
	if chosen != 2 {
		t.Fatalf("callback = %d, want 2", chosen)
	}

	// A replacement connection must inherit neither the view nor its handlers.
	l.forget([]*mod.Connection{{Player: 9, Generation: 1}})
	if l.views[9] == nil {
		t.Fatal("the first player list dropped the view")
	}
	l.forget([]*mod.Connection{{Player: 9, Generation: 2}})
	chosen = 0
	l.press(press)
	if chosen != 0 || l.views[9] != nil || l.retained.screens[9] != nil {
		t.Fatal("replacement connection inherited a retained screen")
	}
}

// TestPressesReachTheirHandler runs a layout's bound panel and the ability
// bar's slot by name, and nothing for a disabled button or one that is gone.
func TestPressesReachTheirHandler(t *testing.T) {
	// Draw a layout with one bound panel, and a disabled button.
	l, client := useLibrary(t)
	p := mod.PlayerOf(0)
	var heard []string
	hear := func(name string) func(mod.Player) { return func(mod.Player) { heard = append(heard, name) } }
	Show(p, Nodes{
		Layout{Src: "shop.xml", Bindings: map[string]Binding{"buy": {OnPress: hear("buy")}, "title": {Text: new("Shop")}}},
		Button{Disabled: true, OnPress: hear("disabled")},
	})
	AbilityBarPresses(p, func(_ mod.Player, slot int) { hear([]string{"first", "second", "third", "fourth"}[slot])(p) })

	// Press each, and what no element answers.
	layout, button := client.only(t, uipb.Kind_KIND_LAYOUT).GetId(), client.only(t, uipb.Kind_KIND_BUTTON).GetId()
	for _, press := range []*mod.UiPressEvent{
		{Node: layout, Action: "buy"},
		{Node: layout, Action: "title"},
		{Node: layout},
		{Node: button},
		{Node: "ability:3"},
		{Node: "ability:4"},
		{Node: "gone"},
		{Player: 5, Node: "ability:0"},
	} {
		l.press(press)
	}
	if len(heard) != 2 || heard[0] != "buy" || heard[1] != "fourth" {
		t.Fatalf("heard %q, want buy and fourth", heard)
	}
}

// TestReturnedPlayerSeesTheScreenAgain sends a returning player the whole
// screen their client lost, and nothing to one the mod shows nothing.
func TestReturnedPlayerSeesTheScreenAgain(t *testing.T) {
	l, client := useLibrary(t)
	Show(mod.PlayerOf(0), Text("Round 1"))
	l.returned(&mod.PlayerReturnedEvent{Connection: &mod.Connection{Player: 0}})
	if len(client.changes) != 2 || !client.last().GetReset_() || len(client.last().GetSet()) != 2 {
		t.Fatalf("a returning player got %v", client.changes)
	}
	l.returned(&mod.PlayerReturnedEvent{Connection: &mod.Connection{Player: 1}})
	if len(client.changes) != 2 {
		t.Fatal("a player shown nothing got a screen")
	}
}
