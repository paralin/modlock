package devtools

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm/profile"
)

// every chooses every entry.
func every(*entry) bool { return true }

// TestRecord keeps one line for each event a person would follow, and none
// for the rest.
func TestRecord(t *testing.T) {
	message := func(kind control.MessageKind) *control.HostEvent {
		return &control.HostEvent{Body: &control.HostEvent_Message{Message: &control.PlayerMessage{Mod: "duel", Slot: 2, Kind: kind, Title: "Round", Text: "Go"}}}
	}
	calls := &profile.CallProfile{Methods: []*profile.MethodCalls{
		{Method: "fine", Counts: &profile.Counts{Calls: 3}}, {Method: "heal", Counts: &profile.Counts{Calls: 3, Refused: 2}},
	}}
	for want, event := range map[string]*control.HostEvent{
		"ready players can join hl_arena":                 {Body: &control.HostEvent_Ready{Ready: &control.ServerReady{Map: "hl_arena"}}},
		"ready players can join":                          {Body: &control.HostEvent_Ready{Ready: &control.ServerReady{}}},
		"started [duel] started":                          {Body: &control.HostEvent_Started{Started: &control.ModStarted{Mod: "duel"}}},
		"started [duel] reloaded":                         {Body: &control.HostEvent_Started{Started: &control.ModStarted{Mod: "duel", Reloaded: true}}},
		"failed [duel] no map":                            {Body: &control.HostEvent_Failed{Failed: &control.ModFailed{Mod: "duel", Error: "no map"}}},
		"log [duel] a\n    b":                             {Body: &control.HostEvent_Log{Log: &control.ModLog{Mod: "duel", Text: "a\nb"}}},
		"message [duel] chat to slot 2: Go":               message(control.MessageKind_MESSAGE_KIND_CHAT),
		"message [duel] center text to slot 2: Go":        message(control.MessageKind_MESSAGE_KIND_CENTER),
		"message [duel] announcement Round to slot 2: Go": message(control.MessageKind_MESSAGE_KIND_ANNOUNCEMENT),
		"chat Ada (slot 1): hi":                           {Body: &control.HostEvent_Chat{Chat: &control.PlayerChat{Slot: 1, Name: "Ada", Text: "hi"}}},
		"player Ada joined in slot 1":                     {Body: &control.HostEvent_Joined{Joined: &control.PlayerJoined{Slot: 1, Name: "Ada"}}},
		"player slot 1 left":                              {Body: &control.HostEvent_Left{Left: &control.PlayerLeft{Slot: 1}}},
		"command_failed /go: nobody is in the game":       {Body: &control.HostEvent_CommandFailed{CommandFailed: &control.CommandFailed{Line: "/go", Reason: "nobody is in the game"}}},
		`slow_frame [duel] {"tookMicros":"9000"}`:         {Body: &control.HostEvent_SlowFrame{SlowFrame: &control.ModSlowFrame{Mod: "duel", Report: &profile.SlowFrame{TookMicros: 9000}}}},
		"refused [duel] the host refused heal 2 times":    {Body: &control.HostEvent_Calls{Calls: &control.ModCalls{Mod: "duel", Profile: calls}}},
		"": {Body: &control.HostEvent_Ui{Ui: &control.UiChanged{Mod: "duel"}}},
	} {
		// Leave out the sequence and the time.
		kept := &journal{}
		kept.record(event)
		var got string
		entries, omitted, _ := kept.read(2, 0, every)
		if len(entries) != 0 {
			got = strings.SplitN(entries[0].String(), " ", 3)[2]
		}
		if got != want || len(entries) > 1 || omitted != 0 {
			t.Errorf("kept %q, want %q", got, want)
		}
	}
}

// TestJournalDropsOld drops the oldest entries past the limit, and keeps the
// sequence of the rest.
func TestJournalDropsOld(t *testing.T) {
	kept := &journal{}
	for range 2*journalLimit + 1 {
		kept.add("log", "duel", "a")
	}
	entries, omitted, _ := kept.read(1, 0, every)
	if len(entries) != 1 || entries[0].sequence != 2*journalLimit+1 || omitted != journalLimit {
		t.Errorf("read %v and left out %d", entries, omitted)
	}
	if entries, omitted, _ := kept.read(5, 2*journalLimit-1, every); len(entries) != 2 || entries[0].sequence != 2*journalLimit || omitted != 0 {
		t.Errorf("after a sequence read %v and left out %d", entries, omitted)
	}
}

// TestJournalAwait waits past the entries nobody asked for, and gives up when
// its context ends.
func TestJournalAwait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		kept := &journal{}
		go func() {
			for _, kind := range []string{"log", "failed"} {
				time.Sleep(time.Second)
				kept.add(kind, "", "")
			}
		}()
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		start := time.Now()
		failed := func(e *entry) bool { return e.kind == "failed" }
		if entries, _ := kept.await(ctx, 1, 0, failed); len(entries) != 1 || time.Since(start) != 2*time.Second {
			t.Errorf("read %v after %v", entries, time.Since(start))
		}
		if entries, _ := kept.await(ctx, 1, 2, failed); entries != nil || time.Since(start) != time.Minute {
			t.Errorf("read %v after %v", entries, time.Since(start))
		}
	})
}
