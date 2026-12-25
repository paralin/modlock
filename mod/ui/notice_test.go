package ui

import (
	"slices"
	"strconv"
	"testing"

	"github.com/paralin/modlock/mod"
	uipb "github.com/paralin/modlock/src/wasm/ui"
)

// texts returns what each label the player sees says, sorted.
func (c *testClient) texts() []string {
	var texts []string
	for _, node := range c.nodes {
		if node.GetKind() == uipb.Kind_KIND_LABEL {
			texts = append(texts, node.GetText())
		}
	}
	slices.Sort(texts)
	return texts
}

// TestNoticesExpire shows each notice for its own time beside the interface,
// and redraws only as one goes.
func TestNoticesExpire(t *testing.T) {
	// Show a notice for four seconds and one for a second.
	l, client := useLibrary(t)
	p := mod.PlayerOf(0)
	l.tick(100)
	Show(p, Text("Round 1"))
	Toast(p, "long")
	ToastFor(p, "short", 1)
	if want := []string{"Round 1", "long", "short"}; !slices.Equal(client.texts(), want) {
		t.Fatalf("the screen reads %q, want %q", client.texts(), want)
	}

	// Let each go in turn.
	sent := len(client.changes)
	l.tick(100.5)
	if len(client.changes) != sent {
		t.Fatal("a frame no notice ended in was sent")
	}
	l.tick(101)
	if want := []string{"Round 1", "long"}; !slices.Equal(client.texts(), want) {
		t.Fatalf("the screen reads %q, want %q", client.texts(), want)
	}
	l.tick(104)
	if want := []string{"Round 1"}; !slices.Equal(client.texts(), want) {
		t.Fatalf("the screen reads %q, want %q", client.texts(), want)
	}
}

// TestNoticesStack keeps the newest notices.
func TestNoticesStack(t *testing.T) {
	_, client := useLibrary(t)
	for i := range maxNotices + 1 {
		Toast(mod.PlayerOf(0), strconv.Itoa(i))
	}
	if want := []string{"1", "2", "3", "4"}; !slices.Equal(client.texts(), want) {
		t.Fatalf("the screen reads %q, want %q", client.texts(), want)
	}
}
