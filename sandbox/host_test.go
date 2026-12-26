package sandbox

import (
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm"
	"github.com/paralin/modlock/src/wasm/effects"
	"github.com/paralin/modlock/src/wasm/ui"
)

// TestShown reports what a mod shows a player and the console commands it
// sends, each as one event that names the mod.
func TestShown(t *testing.T) {
	// Record the events emitted for each call.
	var events []*control.HostEvent
	s := newSandbox(Config{Events: func(event *control.HostEvent) { events = append(events, event) }})
	build := testBuild("hud")
	message := func(m *control.PlayerMessage) *control.HostEvent {
		return &control.HostEvent{Body: &control.HostEvent_Message{Message: m}}
	}
	for _, c := range []struct {
		method  string
		request interface{ MarshalVT() ([]byte, error) }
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
		if reply := s.answer(build, &serviceCalls{}, &wasm.Call{Method: c.method, Request: request}); reply.GetError() != "" {
			t.Fatalf("%s: %s", c.method, reply.GetError())
		}
		if len(events) != 1 || !events[0].EqualVT(c.want) {
			t.Fatalf("%s reported %v, want %v", c.method, events, c.want)
		}
	}
}

// TestKeptFiles reads a file as the build ships it until the mod writes its
// own, which the next session reads, and reads bytes back with ReadFileBytes.
// A name that leaves the mod's files is refused.
func TestKeptFiles(t *testing.T) {
	// Ship one file, keeping the mod's own across sessions.
	const name = "maps/areas.yaml"
	build := &Build{Manifest: &wasm.Manifest{Slug: "hud"}, Data: fstest.MapFS{name: {Data: []byte("shipped")}}}
	config := Config{Files: filepath.Join(t.TempDir(), "files"), Events: func(*control.HostEvent) {}}
	first := newSandbox(config)
	read := func(s *Sandbox, path string) (*wasm.ReadFileResponse, string) {
		request, _ := (&wasm.ReadFileRequest{Path: path}).MarshalVT()
		reply := s.answer(build, &serviceCalls{}, &wasm.Call{Method: "ReadFile", Request: request})
		response := &wasm.ReadFileResponse{}
		if err := response.UnmarshalVT(reply.GetResponse()); err != nil {
			t.Fatal(err)
		}
		return response, reply.GetError()
	}
	write := func(path, text string) string {
		request, _ := (&wasm.WriteFileRequest{Path: path, Text: text}).MarshalVT()
		return first.answer(build, &serviceCalls{}, &wasm.Call{Method: "WriteFile", Request: request}).GetError()
	}

	// Read the shipped file, then the written one in the next session.
	if got, _ := read(first, name); got.GetText() != "shipped" {
		t.Fatalf("read %q, want the shipped file", got.GetText())
	}
	if err := write(name, "written"); err != "" {
		t.Fatal(err)
	}
	if got, _ := read(newSandbox(config), name); got.GetText() != "written" {
		t.Fatalf("the next session read %q, want the written file", got.GetText())
	}

	// Read the raw bytes back with ReadFileBytes.
	rawReq, _ := (&wasm.ReadFileRequest{Path: name}).MarshalVT()
	rawReply := first.answer(build, &serviceCalls{}, &wasm.Call{Method: "ReadFileBytes", Request: rawReq})
	raw := &wasm.ReadFileBytesResponse{}
	if rawReply.GetError() != "" || raw.UnmarshalVT(rawReply.GetResponse()) != nil || string(raw.GetData()) != "written" {
		t.Fatalf("read the bytes %q (err %q), want the written file", raw.GetData(), rawReply.GetError())
	}

	// A missing file has no text, and a name outside the mod's files is refused.
	if got, err := read(first, "missing.yaml"); err != "" || got.Text != nil {
		t.Fatalf("a missing file read %v, %q", got.Text, err)
	}
	if err := write("../hud2/areas.yaml", "x"); err == "" {
		t.Fatal("a write outside the mod's files was accepted")
	}
}
