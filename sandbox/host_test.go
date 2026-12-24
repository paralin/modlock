package sandbox

import (
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/paralin/modlock/sandbox/hostcall"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm"
	metricspb "github.com/paralin/modlock/src/wasm/metrics"
	"github.com/paralin/modlock/src/wasm/players"
	settingspb "github.com/paralin/modlock/src/wasm/settings"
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

// TestKept answers the calls of a mod that keeps state across sessions. The
// player starts at a setting's default, keeps an accepted value, and a
// refused value leaves the kept one. A file reads as the build ships it until
// the mod writes its own, and a name that leaves the mod's files is refused.
func TestKept(t *testing.T) {
	// Declare one choice and ship one file, keeping both across sessions.
	manifest := &wasm.Manifest{Slug: "hud", Settings: []*settingspb.Setting{{
		Key:     "layout",
		Label:   "Layout",
		Kind:    settingspb.Setting_KIND_CHOICE,
		Choices: []*settingspb.SettingChoice{{Value: "corner"}, {Value: "center"}},
	}}}
	build := &Build{Manifest: manifest, Data: fstest.MapFS{"maps/areas.yaml": {Data: []byte("shipped")}}}
	dir := t.TempDir()
	session := func() *guest {
		return mustGuest(t, Config{
			Settings: filepath.Join(dir, "settings.json"),
			Files:    filepath.Join(dir, "files"),
			Events:   func(*control.HostEvent) {},
		}, build)
	}
	read := func(g *guest) string {
		request, _ := (&settingspb.PlayerSettingRequest{Key: "layout"}).MarshalVT()
		response := &settingspb.SettingResponse{}
		if err := response.UnmarshalVT(g.answer(&wasm.Call{Method: "PlayerSetting", Request: request}).GetResponse()); err != nil {
			t.Fatal(err)
		}
		return response.GetValue()
	}
	set := func(g *guest, value string) {
		request, _ := (&settingspb.SetPlayerSettingRequest{Key: "layout", Value: value}).MarshalVT()
		g.answer(&wasm.Call{Method: "SetPlayerSetting", Request: request})
	}

	// Start at the default, keep the accepted value and refuse the other.
	first := session()
	if got := read(first); got != "corner" {
		t.Fatalf("started at %q, want corner", got)
	}
	set(first, "center")
	set(first, "top")
	if got := read(session()); got != "center" {
		t.Fatalf("the next session read %q, want center", got)
	}

	// Read the shipped file, then the written one in the next session.
	readFile := func(g *guest, name string) (*wasm.ReadFileResponse, string) {
		request, _ := (&wasm.ReadFileRequest{Path: name}).MarshalVT()
		reply := g.answer(&wasm.Call{Method: "ReadFile", Request: request})
		response := &wasm.ReadFileResponse{}
		if err := response.UnmarshalVT(reply.GetResponse()); err != nil {
			t.Fatal(err)
		}
		return response, reply.GetError()
	}
	writeFile := func(g *guest, name, text string) string {
		request, _ := (&wasm.WriteFileRequest{Path: name, Text: text}).MarshalVT()
		return g.answer(&wasm.Call{Method: "WriteFile", Request: request}).GetError()
	}
	if got, _ := readFile(first, "maps/areas.yaml"); got.GetText() != "shipped" {
		t.Fatalf("read %q, want the shipped file", got.GetText())
	}
	if err := writeFile(first, "maps/areas.yaml", "written"); err != "" {
		t.Fatal(err)
	}
	if got, _ := readFile(session(), "maps/areas.yaml"); got.GetText() != "written" {
		t.Fatalf("the next session read %q, want the written file", got.GetText())
	}

	// A missing file has no text, and a name outside the mod's files is refused.
	if got, err := readFile(first, "missing.yaml"); err != "" || got.Text != nil {
		t.Fatalf("a missing file read %v, %q", got.Text, err)
	}
	if err := writeFile(first, "../hud2/areas.yaml", "x"); err == "" {
		t.Fatal("a write outside the mod's files was accepted")
	}
}
