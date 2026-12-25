package ui

import (
	"slices"
	"strconv"
	"testing"

	"github.com/paralin/modlock/mod"
	uipb "github.com/paralin/modlock/src/wasm/ui"
)

// TestSheets adds each sheet once, to every screen, and refuses a path the
// renderer cannot load.
func TestSheets(t *testing.T) {
	_, client := useLibrary(t)
	Show(mod.PlayerOf(0), Text("Round 1"))
	for path, want := range map[string]bool{
		"hud.css": true, "panels/shop.css": true,
		"hud.xml": false, "../hud.css": false, "/hud.css": false, "a b.css": false, "": false,
	} {
		if got := Sheet(path); got != want {
			t.Errorf("Sheet(%q) = %v, want %v", path, got, want)
		}
	}
	sheets := client.nodes[""].GetSheets()
	if len(sheets) != 2 || !slices.Contains(sheets, "hud.css") || !slices.Contains(sheets, "panels/shop.css") {
		t.Fatalf("the screen holds the sheets %q", sheets)
	}
	sent := len(client.changes)
	if !Sheet("hud.css") || len(client.changes) != sent {
		t.Fatal("a sheet added before was sent again")
	}
}

// TestRoutes stores, replaces and removes a route, and refuses a name or a
// value a layout could not read.
func TestRoutes(t *testing.T) {
	_, client := useLibrary(t)
	p := mod.PlayerOf(0)
	if Route(p, "a b", "1") || Route(p, "", "1") || Route(p, "shop", "{") || len(client.changes) != 0 {
		t.Fatal("a route no layout could read was sent")
	}
	for _, value := range []string{`{"souls":1}`, `{"souls":2}`} {
		if !Route(p, "shop", value) || client.nodes["route:shop"].GetData() != value {
			t.Fatalf("the route holds %v, want %s", client.nodes["route:shop"], value)
		}
	}
	if !Route(p, "shop", "") || !Route(p, "gone", "") || client.nodes["route:shop"] != nil {
		t.Fatal("a removed route is still there")
	}
}

// TestSounds numbers each sound and keeps the newest few.
func TestSounds(t *testing.T) {
	_, client := useLibrary(t)
	for i := range maxCues + 2 {
		Sound(mod.PlayerOf(0), "tick"+strconv.Itoa(i), 0)
	}
	cues := client.nodes[""].GetCues()
	if len(cues) != maxCues || cues[0].GetSound() != "tick2" || cues[0].GetNumber() != 3 {
		t.Fatalf("the screen holds the sounds %v", cues)
	}
}

// TestScreenOptions sets what the root says about the game's own HUD, the
// cursor and the frame, each until the next call.
func TestScreenOptions(t *testing.T) {
	// Set them all.
	_, client := useLibrary(t)
	p := mod.PlayerOf(0)
	HideHud(p, Souls, Minimap)
	FreeCursor(p, true)
	FreeCursor(p, true)
	InHudFrame(p, true)
	OverShop(p, true)
	root := client.nodes[""]
	if !slices.Equal(root.GetHideHud(), []uipb.HudPart{uipb.HudPart_HUD_PART_SOULS, uipb.HudPart_HUD_PART_MINIMAP}) {
		t.Errorf("the screen hides %v", root.GetHideHud())
	}
	if !root.GetFreeCursor() || root.GetFreeCursorAsks() != 2 || root.GetFrame() != uipb.Frame_FRAME_HUD || !root.GetOverShop() {
		t.Errorf("the root is %v", root)
	}

	// Take them back.
	HideHud(p)
	FreeCursor(p, false)
	InHudFrame(p, false)
	OverShop(p, false)
	root = client.nodes[""]
	if len(root.GetHideHud()) != 0 || root.GetFreeCursor() || root.GetFrame() == uipb.Frame_FRAME_HUD || root.GetOverShop() {
		t.Errorf("the root is still %v", root)
	}
	if _, ok := CursorFree(p); ok {
		t.Error("read the cursor of a player without a hero")
	}
}
