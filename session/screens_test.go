package session

import (
	"bufio"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm/ui"
)

// relayOrigin is the relay page's origin in these tests.
const relayOrigin = "https://relay.example"

// guest is the account of another player in these tests, in slot 0.
const guest = 76561198000000002

// guestScreens returns the screens of a server the guest joined, where the
// arena mod shows it a button labeled text.
func guestScreens(text string) *Screens {
	screens := NewScreens(0)
	screens.Handle(joined(0, guest))
	screens.Handle(shown(0, "arena", text))
	return screens
}

// TestRelayStreamsTheLocalPlayer streams the local player's screen to the
// relay page, and nothing of another player's.
func TestRelayStreamsTheLocalPlayer(t *testing.T) {
	// The guest is shown a button; the local player is not.
	const local = 76561198000000001
	screens := NewScreens(local)
	server := httptest.NewServer(NewRelay(relayOrigin, screens.Screen))
	defer server.Close()
	screens.Handle(joined(0, guest))
	screens.Handle(shown(0, "arena", "Other"))
	screens.Handle(joined(1, local))

	// The stream starts with the local player's empty screen.
	response, err := http.DefaultClient.Do(relayRequest(t, server.URL+"/panorama/stream"))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.Header.Get("Access-Control-Allow-Origin") != relayOrigin {
		t.Fatalf("the relay was not admitted: %v", response.Header)
	}
	lines := bufio.NewScanner(response.Body)
	if first := next(t, lines); len(first.GetTrees()) != 0 {
		t.Fatalf("the local player saw another player's screen: %v", first)
	}

	// A change to the local player's interface arrives as the next screen,
	// and the other player's change sends no frame.
	screens.Handle(shown(0, "arena", "Still other"))
	screens.Handle(shown(1, "arena", "Ready"))
	if screen := next(t, lines); label(screen) != "Ready" {
		t.Fatalf("unexpected screen %v", screen)
	}

	// A player who leaves has an empty screen.
	screens.Handle(&control.HostEvent{Body: &control.HostEvent_Left{Left: &control.PlayerLeft{Slot: 1}}})
	if screen, present, _ := screens.Player(local); present || len(screen.GetTrees()) != 0 {
		t.Fatalf("a player who left kept a screen: %v, present %v", screen, present)
	}
}

// TestMirrorFollowsAGuest carries another player's screen to a mirror as
// changes, as a host does for a guest.
func TestMirrorFollowsAGuest(t *testing.T) {
	// The first screen reaches the mirror whole.
	screens := guestScreens("Ready")
	mirror := NewMirror()
	sent, present, _ := screens.Player(guest)
	if !present {
		t.Fatal("a joined guest is not in the server")
	}
	mirror.Apply(Changes(&ui.Screen{}, sent), true, false)

	// A later change reaches it as the one node that changed.
	screens.Handle(shown(0, "arena", "Go"))
	now, _, _ := screens.Player(guest)
	changes := Changes(sent, now)
	if len(changes) != 1 || changes["arena"].GetReset_() || len(changes["arena"].GetSet()) != 1 {
		t.Fatalf("the change was not one node: %v", changes)
	}
	mirror.Apply(changes, false, false)
	if screen, _ := mirror.Screen(); label(screen) != "Go" || !screen.EqualVT(now) {
		t.Fatalf("the mirror shows %v", screen)
	}

	// A tree the mod hides is cleared.
	screens.Handle(hidden(0, "arena"))
	gone, _, _ := screens.Player(guest)
	mirror.Apply(Changes(now, gone), false, false)
	if screen, _ := mirror.Screen(); len(screen.GetTrees()) != 0 {
		t.Fatalf("the hidden tree stayed: %v", screen)
	}
}

// TestReloadStartsALifetime clears and redraws the same nodes before the guest
// samples them. They start another lifetime, which a daemon's snapshot and the
// guest's changes both carry.
func TestReloadStartsALifetime(t *testing.T) {
	// Reload the mod, then relay the server's snapshot.
	screens := guestScreens("Go")
	before, _, _ := screens.Player(guest)
	screens.Handle(hidden(0, "arena"))
	screens.Handle(shown(0, "arena", "Go"))
	relay := NewScreens(0)
	for _, event := range screens.Snapshot() {
		relay.Handle(event)
	}

	// The changes keep the lifetime, even though both frames hold the same
	// nodes.
	after, _, _ := relay.Player(guest)
	changes := Changes(before, after)
	if !changes["arena"].GetReset_() || changes["arena"].GetGeneration() != before.GetTrees()[0].GetGeneration()+1 {
		t.Fatalf("the reload lost its lifetime: %v", changes)
	}
	mirrorChanges(t, before, after)
}

// TestRestartStartsALifetime gives a new owner's screen another lifetime than
// any of the last owner's, even with the same mod and nodes.
func TestRestartStartsALifetime(t *testing.T) {
	// Take the last owner's first screen and the one after a reload.
	screens := guestScreens("Go")
	first, _, _ := screens.Player(guest)
	screens.Handle(hidden(0, "arena"))
	screens.Handle(shown(0, "arena", "Go"))
	reloaded, _, _ := screens.Player(guest)

	// Compare the new owner's with each.
	fresh, _, _ := guestScreens("Go").Player(guest)
	for _, before := range []*ui.Screen{first, reloaded} {
		changes := Changes(before, fresh)
		if !changes["arena"].GetReset_() || changes["arena"].GetGeneration() == before.GetTrees()[0].GetGeneration() {
			t.Fatalf("the restarted owner reused a lifetime: %v", changes)
		}
		mirrorChanges(t, before, fresh)
	}
}

// TestStartStartsARun gives a mod that starts again another run on every
// player's screen, which a snapshot and a guest's changes both carry. A mod
// that only clears its interface, or another mod's start, keeps the run.
func TestStartStartsARun(t *testing.T) {
	// Clear and redraw the interface, and start another mod.
	screens := guestScreens("Go")
	first, _, _ := screens.Player(guest)
	screens.Handle(hidden(0, "arena"))
	screens.Handle(shown(0, "arena", "Go"))
	screens.Handle(started("other"))
	cleared, _, _ := screens.Player(guest)
	run := first.GetTrees()[0].GetRun()
	if run == 0 || cleared.GetTrees()[0].GetRun() != run {
		t.Fatalf("a clear changed the run %d: %v", run, cleared)
	}

	// Start the mod again. It draws as it starts, before its start is reported,
	// so the nodes already shown move to its new run.
	screens.Handle(started("arena"))
	restarted, _, _ := screens.Player(guest)
	if restarted.GetTrees()[0].GetRun() == run {
		t.Fatalf("the started mod kept its last run: %v", restarted)
	}
	relay := NewScreens(0)
	for _, event := range screens.Snapshot() {
		relay.Handle(event)
	}
	if relayed, _, _ := relay.Player(guest); !relayed.EqualVT(restarted) {
		t.Fatalf("the snapshot shows %v, want %v", relayed, restarted)
	}
	mirrorChanges(t, cleared, restarted)
}

// mirrorChanges checks that a mirror showing before shows after once it has
// their changes, lifetime included.
func mirrorChanges(t *testing.T, before, after *ui.Screen) {
	t.Helper()
	mirror := NewMirror()
	mirror.Apply(Changes(&ui.Screen{}, before), true, false)
	mirror.Apply(Changes(before, after), false, false)
	if screen, _ := mirror.Screen(); !screen.EqualVT(after) {
		t.Fatalf("the mirror shows %v, want %v", screen, after)
	}
}

// TestScreensCarryThePause marks every screen while the game is paused, in
// the snapshot a later stream starts from and in a guest's mirror, so a
// renderer that joins during a pause holds its game-clock timelines.
func TestScreensCarryThePause(t *testing.T) {
	// The game pauses while a guest is shown a panel.
	const guest = 76561198000000002
	screens := NewScreens(0)
	screens.Handle(joined(0, guest))
	screens.Handle(shown(0, "arena", "Held"))
	screens.Handle(paused(true))
	if screen, _, _ := screens.Player(guest); !screen.GetPaused() {
		t.Fatal("a paused game's screen is not paused")
	}

	// A feed that starts now replays the pause after the trees.
	later := NewScreens(0)
	for _, event := range screens.Snapshot() {
		later.Handle(event)
	}
	sent, _, _ := later.Player(guest)
	if !sent.GetPaused() || label(sent) != "Held" {
		t.Fatalf("the snapshot lost the pause or the tree: %v", sent)
	}

	// The guest's mirror holds the pause, and drops it on the resume.
	mirror := NewMirror()
	mirror.Apply(Changes(&ui.Screen{}, sent), true, sent.GetPaused())
	if screen, _ := mirror.Screen(); !screen.GetPaused() {
		t.Fatal("the mirror lost the pause")
	}
	screens.Handle(paused(false))
	resumed, _, _ := screens.Player(guest)
	mirror.Apply(Changes(sent, resumed), false, resumed.GetPaused())
	if screen, _ := mirror.Screen(); screen.GetPaused() || label(screen) != "Held" {
		t.Fatalf("the resumed mirror is wrong: %v", screen)
	}
}

// paused is the host's report that the game paused or resumed.
func paused(paused bool) *control.HostEvent {
	return &control.HostEvent{Body: &control.HostEvent_Paused{Paused: &control.GamePaused{Paused: paused}}}
}

// TestRelayKeepsAlive writes the keepalive while the screen is unchanged,
// and a changed screen before any keepalive after it, so a quiet stream still
// shows the renderer it delivers.
func TestRelayKeepsAlive(t *testing.T) {
	// A relay that keeps alive every 20 ms.
	screens := NewScreens(1)
	screens.Handle(joined(0, 1))
	screens.Handle(shown(0, "arena", "Ready"))
	relay := NewRelay(relayOrigin, screens.Screen)
	relay.keepalive = 20 * time.Millisecond
	server := httptest.NewServer(relay)
	defer server.Close()
	client := &http.Client{Timeout: 10 * time.Second}
	response, err := client.Do(relayRequest(t, server.URL+"/panorama/stream"))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	lines := bufio.NewScanner(response.Body)

	// The screen comes first, then a keepalive for each quiet wait.
	if screen := next(t, lines); label(screen) != "Ready" {
		t.Fatalf("unexpected screen %v", screen)
	}
	for range 2 {
		if !lines.Scan() || lines.Text()+"\n" != AliveLine {
			t.Fatalf("expected the keepalive, read %q", lines.Text())
		}
	}

	// A player who leaves gets the empty screen before the next keepalive.
	screens.Handle(&control.HostEvent{Body: &control.HostEvent_Left{Left: &control.PlayerLeft{Slot: 0}}})
	for lines.Scan() && lines.Text()+"\n" == AliveLine {
	}
	sequence, _, _ := strings.Cut(lines.Text(), ":")
	if sequence != "~2" {
		t.Fatalf("expected the second screen, read %q", lines.Text())
	}
}

// TestScreensRefuseOtherPages refuses pages that are not the game's relay.
func TestScreensRefuseOtherPages(t *testing.T) {
	server := httptest.NewServer(NewRelay(relayOrigin, NewMirror().Screen))
	defer server.Close()
	for name, header := range map[string]http.Header{
		"another site":      {"Origin": {"https://other.example"}, "User-Agent": {RelayAgent}},
		"a browser":         {"Origin": {relayOrigin}, "User-Agent": {"Mozilla/5.0"}},
		"a rebound address": {"Host": {"attacker.example"}},
	} {
		request, err := http.NewRequest(http.MethodGet, server.URL+"/panorama/stream", nil)
		if err != nil {
			t.Fatal(err)
		}
		request.Header = header
		if host := header.Get("Host"); host != "" {
			request.Host = host
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusForbidden {
			t.Errorf("%s was answered with %d", name, response.StatusCode)
		}
	}
}

// relayRequest returns a request as the game's relay page sends it.
func relayRequest(t *testing.T, url string) *http.Request {
	// Name the relay's origin and the game's panel.
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Origin", relayOrigin)
	request.Header.Set("User-Agent", "Mozilla/5.0 Valve Source2 HTML/1.0")
	return request
}

// next reads the next screen from the stream.
func next(t *testing.T, lines *bufio.Scanner) *ui.Screen {
	// Read one packed line.
	t.Helper()
	if !lines.Scan() {
		t.Fatalf("the stream ended: %v", lines.Err())
	}
	sequence, packed, ok := strings.Cut(strings.TrimPrefix(lines.Text(), "~"), ":")
	if !ok || sequence == "" {
		t.Fatalf("not a packed line: %q", lines.Text())
	}
	// Relay pages send no title part for an empty packed frame, so even an
	// empty screen must pack to at least one character.
	if packed == "" {
		t.Fatalf("the screen packed to nothing: %q", lines.Text())
	}

	// Unpack it into a screen.
	var frame []byte
	for _, char := range packed {
		if char >= 0x100 {
			char -= 0x100
		}
		frame = append(frame, byte(char))
	}
	screen := &ui.Screen{}
	if err := screen.UnmarshalVT(frame); err != nil {
		t.Fatal(err)
	}
	return screen
}

// label returns the text of the button the arena mod shows, if any.
func label(screen *ui.Screen) string {
	for _, tree := range screen.GetTrees() {
		for _, node := range tree.GetNodes() {
			if tree.GetMod() == "arena" && node.GetId() == "b" {
				return node.GetText()
			}
		}
	}
	return ""
}

// joined is the event of a person joining in slot.
func joined(slot int32, account uint64) *control.HostEvent {
	return &control.HostEvent{Body: &control.HostEvent_Joined{Joined: &control.PlayerJoined{Slot: slot, SteamId: account}}}
}

// shown is the event of mod showing the player in slot a button labeled text.
func shown(slot int32, mod, text string) *control.HostEvent {
	change := &ui.Change{Reset_: true, Set: []*ui.Node{
		{Id: "", Children: []string{"b"}},
		{Id: "b", Kind: ui.Kind_KIND_BUTTON, Text: text},
	}}
	return &control.HostEvent{Body: &control.HostEvent_Ui{Ui: &control.UiChanged{Mod: mod, Slot: slot, Change: change}}}
}

// hidden is the event of mod clearing what it shows the player in slot.
func hidden(slot int32, mod string) *control.HostEvent {
	return &control.HostEvent{Body: &control.HostEvent_Ui{Ui: &control.UiChanged{Mod: mod, Slot: slot, Change: &ui.Change{Reset_: true}}}}
}

// started is the event of mod starting.
func started(mod string) *control.HostEvent {
	return &control.HostEvent{Body: &control.HostEvent_Started{Started: &control.ModStarted{Mod: mod}}}
}

// TestServedNamesContentAddons shows the renderer which content addon holds
// each mod's layouts: the addon its content names, the rebuilt one after a
// reload, and none for a mod with no layouts.
func TestServedNamesContentAddons(t *testing.T) {
	// A screen with two mods' trees, one of which ships layouts.
	screens := NewScreens(0)
	screens.Handle(joined(0, 76561198000000001))
	screens.Handle(shown(0, "arena", "Ready"))
	screens.Handle(shown(0, "plain", "Ready"))
	content := fstest.MapFS{
		"panorama/layout/arena-0123abcd/shop.vxml_c": {Data: []byte("layout")},
		"panorama/styles/other-89abcdef/hud.vcss_c":  {Data: []byte("sheet")},
		"panorama/layout/not-an-addon/shop.vxml_c":   {Data: []byte("layout")},
		"panorama/scripts/arena-0123abcd/shop.vjs_c": {Data: []byte("script")},
	}
	served := &Served{config: Interface{Screen: screens.Screen}, addons: ContentAddons(content)}
	addons := func() map[string]string {
		screen, _ := served.screen()
		named := make(map[string]string)
		for _, tree := range screen.GetTrees() {
			named[tree.GetMod()] = tree.GetAddon()
		}
		return named
	}

	// The mod with layouts names its addon; the other names none.
	if got := addons(); got["arena"] != "arena-0123abcd" || got["plain"] != "" || len(got) != 2 {
		t.Fatalf("addons of the screen's trees: %v", got)
	}

	// A rebuild's content takes over the mod's addon.
	served.mu.Lock()
	maps.Copy(served.addons, ContentAddons(fstest.MapFS{"panorama/layout/arena-4567cdef/shop.vxml_c": {}}))
	served.mu.Unlock()
	if got := addons(); got["arena"] != "arena-4567cdef" {
		t.Fatalf("addon after a rebuild: %v", got)
	}
}
