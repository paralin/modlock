package sandbox

import (
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/paralin/modlock/sandbox/hostcall"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm"
	"github.com/paralin/modlock/src/wasm/effects"
	metricspb "github.com/paralin/modlock/src/wasm/metrics"
	"github.com/paralin/modlock/src/wasm/players"
	settingspb "github.com/paralin/modlock/src/wasm/settings"
	"github.com/paralin/modlock/src/wasm/ui"
)

// mustGuest admits build to a new session's host.
func mustGuest(t *testing.T, config Config, build *Build) *guest {
	t.Helper()
	g, err := newGuest(newHost(config), "build", build)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// TestMetrics adds up the player's declared metrics and logs a call the
// declaration refuses.
func TestMetrics(t *testing.T) {
	// Declare one labeled count and record what the session logs.
	manifest := &wasm.Manifest{Slug: "hud", Metrics: []*metricspb.Metric{
		{Name: "hud.opened", Kind: metricspb.Metric_KIND_COUNT, Labels: []string{"compact"}},
	}}
	var logged []string
	g := mustGuest(t, Config{Events: func(event *control.HostEvent) {
		logged = append(logged, event.GetLog().GetText())
	}}, &Build{Manifest: manifest})
	add := func(name, label string) {
		request, _ := (&metricspb.AddMetricRequest{Name: name, Label: &label}).MarshalVT()
		g.answer(&wasm.Call{Method: "AddMetric", Request: request})
	}

	// Count the declared label and refuse an undeclared label and metric.
	add("hud.opened", "compact")
	add("hud.opened", "compact")
	add("hud.opened", "minimal")
	add("hud.closed", "")
	if got, want := g.host.tallies["hud"].Text(), "hud.opened[compact] 2"; got != want {
		t.Errorf("totals %q, want %q", got, want)
	}
	if len(logged) != 2 {
		t.Errorf("logged %q, want the two refused calls", logged)
	}
}

// TestShown reports what a mod shows a player and the console commands it
// sends, each as one event that names the mod.
func TestShown(t *testing.T) {
	// Record the events.
	var events []*control.HostEvent
	g := mustGuest(t, Config{Events: func(event *control.HostEvent) { events = append(events, event) }},
		&Build{Manifest: &wasm.Manifest{Slug: "hud"}})
	message := func(message *control.PlayerMessage) *control.HostEvent {
		return &control.HostEvent{Body: &control.HostEvent_Message{Message: message}}
	}
	for _, c := range []struct {
		method  string
		request hostcall.Message
		want    *control.HostEvent
	}{{
		"Chat", &effects.ChatRequest{Text: "hi"},
		message(&control.PlayerMessage{Mod: "hud", Kind: control.MessageKind_MESSAGE_KIND_CHAT, Text: "hi"}),
	}, {
		"CenterText", &effects.CenterTextRequest{Player: 2, Text: "Go!"},
		message(&control.PlayerMessage{Mod: "hud", Slot: 2, Kind: control.MessageKind_MESSAGE_KIND_CENTER, Text: "Go!"}),
	}, {
		"Announce", &effects.AnnounceRequest{Title: "Round 1", Text: "Hide"},
		message(&control.PlayerMessage{Mod: "hud", Kind: control.MessageKind_MESSAGE_KIND_ANNOUNCEMENT, Title: "Round 1", Text: "Hide"}),
	}, {
		"ServerCommand", &wasm.ServerCommandRequest{Command: "sv_cheats 1"},
		&control.HostEvent{Body: &control.HostEvent_Log{Log: &control.ModLog{Mod: "hud", Text: "server command: sv_cheats 1"}}},
	}, {
		"Ui", &ui.UiRequest{Player: 3},
		&control.HostEvent{Body: &control.HostEvent_Ui{Ui: &control.UiChanged{Mod: "hud", Slot: 3}}},
	}} {
		// Make the call, which reports one event.
		events = nil
		request, _ := c.request.MarshalVT()
		if reply := g.answer(&wasm.Call{Method: c.method, Request: request}); reply.GetError() != "" {
			t.Fatalf("%s: %s", c.method, reply.GetError())
		}
		if len(events) != 1 || !events[0].EqualVT(c.want) {
			t.Fatalf("%s reported %v, want %v", c.method, events, c.want)
		}
	}
}

// TestHandoff hands the game's and the player's state to the next build, hands
// off none for a bot, and forgets state handed off empty.
func TestHandoff(t *testing.T) {
	g := mustGuest(t, Config{}, &Build{Manifest: &wasm.Manifest{Slug: "hud"}})
	call := func(method string, request hostcall.Message) string {
		data, _ := request.MarshalVT()
		reply := g.answer(&wasm.Call{Method: method, Request: data})
		response := &wasm.HandedOffResponse{}
		if err := response.UnmarshalVT(reply.GetResponse()); err != nil {
			t.Fatal(err)
		}
		return response.GetText()
	}
	read := func(slot int32) (string, string) {
		return call("HandedOff", &wasm.Empty{}), call("PlayerHandedOff", &players.PlayerRequest{Player: slot})
	}

	call("Handoff", &wasm.HandoffRequest{Text: "round 2"})
	call("PlayerHandoff", &wasm.HandoffPlayerRequest{Player: 0, Text: "browser open"})
	call("PlayerHandoff", &wasm.HandoffPlayerRequest{Player: 3, Text: "bot"})
	if game, own := read(0); game != "round 2" || own != "browser open" {
		t.Fatalf("read %q and %q, want the handoff state", game, own)
	}
	if _, bot := read(3); bot != "" {
		t.Fatalf("a bot read %q, want none", bot)
	}
	call("PlayerHandoff", &wasm.HandoffPlayerRequest{Player: 0})
	if _, own := read(0); own != "" {
		t.Fatalf("read %q after forgetting, want none", own)
	}
}

// answerAs makes a mod's call and decodes its response into response. It
// returns what the host refused the call for, if it did.
func answerAs(t *testing.T, g *guest, method string, request, response hostcall.Message) string {
	t.Helper()
	data, _ := request.MarshalVT()
	reply := g.answer(&wasm.Call{Method: method, Request: data})
	if err := response.UnmarshalVT(reply.GetResponse()); err != nil {
		t.Fatal(err)
	}
	return reply.GetError()
}

// TestKeptSettings starts the player at a setting's default and keeps an
// accepted value across sessions. A refused value leaves the kept one.
func TestKeptSettings(t *testing.T) {
	// Declare one choice, kept across sessions.
	build := &Build{Manifest: &wasm.Manifest{Slug: "hud", Settings: []*settingspb.Setting{{
		Key:     "layout",
		Label:   "Layout",
		Kind:    settingspb.Setting_KIND_CHOICE,
		Choices: []*settingspb.SettingChoice{{Value: "corner"}, {Value: "center"}},
	}}}}
	config := Config{Settings: filepath.Join(t.TempDir(), "settings.json"), Events: func(*control.HostEvent) {}}
	read := func(g *guest) string {
		response := &settingspb.SettingResponse{}
		answerAs(t, g, "PlayerSetting", &settingspb.PlayerSettingRequest{Key: "layout"}, response)
		return response.GetValue()
	}

	// Start at the default, keep the accepted value and refuse the other.
	first := mustGuest(t, config, build)
	if got := read(first); got != "corner" {
		t.Fatalf("started at %q, want corner", got)
	}
	for _, value := range []string{"center", "top"} {
		answerAs(t, first, "SetPlayerSetting", &settingspb.SetPlayerSettingRequest{Key: "layout", Value: value}, &wasm.Empty{})
	}
	if got := read(mustGuest(t, config, build)); got != "center" {
		t.Fatalf("the next session read %q, want center", got)
	}
}

// TestKeptFiles reads a file as the build ships it until the mod writes its
// own, which the next session reads. A name that leaves the mod's files is
// refused.
func TestKeptFiles(t *testing.T) {
	// Ship one file, keeping the mod's own across sessions.
	const name = "maps/areas.yaml"
	build := &Build{Manifest: &wasm.Manifest{Slug: "hud"}, Data: fstest.MapFS{name: {Data: []byte("shipped")}}}
	config := Config{Files: filepath.Join(t.TempDir(), "files"), Events: func(*control.HostEvent) {}}
	first := mustGuest(t, config, build)
	read := func(g *guest, name string) (*wasm.ReadFileResponse, string) {
		response := &wasm.ReadFileResponse{}
		return response, answerAs(t, g, "ReadFile", &wasm.ReadFileRequest{Path: name}, response)
	}
	write := func(name, text string) string {
		return answerAs(t, first, "WriteFile", &wasm.WriteFileRequest{Path: name, Text: text}, &wasm.Empty{})
	}

	// Read the shipped file, then the written one in the next session.
	if got, _ := read(first, name); got.GetText() != "shipped" {
		t.Fatalf("read %q, want the shipped file", got.GetText())
	}
	if err := write(name, "written"); err != "" {
		t.Fatal(err)
	}
	if got, _ := read(mustGuest(t, config, build), name); got.GetText() != "written" {
		t.Fatalf("the next session read %q, want the written file", got.GetText())
	}
	raw := &wasm.ReadFileBytesResponse{}
	if answerAs(t, first, "ReadFileBytes", &wasm.ReadFileRequest{Path: name}, raw); string(raw.GetData()) != "written" {
		t.Fatalf("read the bytes %q, want the written file", raw.GetData())
	}

	// A missing file has no text, and a name outside the mod's files is refused.
	if got, err := read(first, "missing.yaml"); err != "" || got.Text != nil {
		t.Fatalf("a missing file read %v, %q", got.Text, err)
	}
	if err := write("../hud2/areas.yaml", "x"); err == "" {
		t.Fatal("a write outside the mod's files was accepted")
	}
}
