package session

import (
	"bufio"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm/ui"
)

// addonLayout is a layout in a content addon of the mod arena.
const addonLayout = "panorama/layout/arena-0123abcd/board.vxml_c"

// emptyGame lays out a game that has a gameinfo.gi to mount in and no archive.
func emptyGame(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	info := filepath.Join(dir, "game", "citadel", "gameinfo.gi")
	if err := os.MkdirAll(filepath.Dir(info), 0o755); err != nil {
		t.Fatal(err)
	}
	stock := "\"GameInfo\"\n{\n\tFileSystem\n\t{\n\t\tSearchPaths\n\t\t{\n\t\t\tGame\t\t\t\tcitadel\n\t\t}\n\t}\n}\n"
	if err := os.WriteFile(info, []byte(stock), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestServed serves a player's screen with each tree naming the addon its mod
// mounted, follows a rebuilt one, and gives the game back when it stops.
func TestServed(t *testing.T) {
	// Mount a mod's content and serve its screen on a free port.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	_ = listener.Close()
	screens := NewScreens(0)
	screens.Handle(joined(0, 1))
	screens.Handle(shown(0, "arena", "Ready"))
	game := emptyGame(t)
	served := StartInterface(Interface{
		Address: address,
		Relay:   relayOrigin,
		Content: fstest.MapFS{addonLayout: {Data: []byte("layout")}},
		GameDir: game,
		Screen:  screens.Screen,
		Events:  func(event *control.HostEvent) { t.Errorf("reported %v", event) },
	})
	defer served.Stop()
	addon := func() string {
		response, err := http.DefaultClient.Do(relayRequest(t, "http://"+address+"/panorama/stream"))
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		return next(t, bufio.NewScanner(response.Body)).GetTrees()[0].GetAddon()
	}
	if got := addon(); got != "arena-0123abcd" {
		t.Fatalf("the tree names the addon %q", got)
	}

	// Rebuild the mod, whose changed content takes another addon.
	built := t.TempDir()
	layout := filepath.Join(built, "panorama", "layout", "arena-4567cdef", "board.vxml_c")
	if err := os.MkdirAll(filepath.Dir(layout), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(layout, []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	served.AddContent(built)
	if got := addon(); got != "arena-4567cdef" {
		t.Fatalf("after the rebuild the tree names the addon %q", got)
	}

	// Stop twice, which leaves the game's file as it was.
	served.Stop()
	served.Stop()
	info, err := os.ReadFile(filepath.Join(game, "game", "citadel", "gameinfo.gi"))
	if err != nil || strings.Contains(string(info), "modlock") {
		t.Fatalf("the game kept the mount: %s, %v", info, err)
	}
	if _, err := net.Dial("tcp", address); err == nil {
		t.Fatal("the screen is still served")
	}
}

// TestServedReportsFailures leaves the session running when the game takes no
// package or another program has the address, and says what is off.
func TestServedReportsFailures(t *testing.T) {
	// Start with a game that is not there and an address that is taken.
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	var failures []string
	served := StartInterface(Interface{
		Address: taken.Addr().String(),
		Content: fstest.MapFS{addonLayout: {Data: []byte("layout")}},
		GameDir: filepath.Join(t.TempDir(), "missing"),
		Screen:  func() (*ui.Screen, <-chan struct{}) { return &ui.Screen{}, nil },
		Events:  func(event *control.HostEvent) { failures = append(failures, event.GetFailed().GetError()) },
	})

	// Add the content of a mod that has some, and of one that has none.
	built := t.TempDir()
	layout := filepath.Join(built, filepath.FromSlash(addonLayout))
	if err := os.MkdirAll(filepath.Dir(layout), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(layout, []byte("layout"), 0o644); err != nil {
		t.Fatal(err)
	}
	served.AddContent(built)
	served.AddContent(t.TempDir())
	served.Stop()

	// Each failure was reported once, in order.
	want := []string{"the game shows no mod interfaces or content", "mod interfaces are off", "the game has no mod package"}
	if len(failures) != len(want) {
		t.Fatalf("reported %q, want %q", failures, want)
	}
	for i, prefix := range want {
		if !strings.HasPrefix(failures[i], prefix) {
			t.Errorf("reported %q, want %q", failures[i], prefix)
		}
	}
}

// TestNilServed serves nothing, as a session without a game.
func TestNilServed(t *testing.T) {
	var served *Served
	served.AddContent("mod")
	served.Stop()
}
