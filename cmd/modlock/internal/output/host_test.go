package output_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/cmd/modlock/internal/output/outputtest"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm/profile"
)

// lines returns what a person reads of the events, in order, from standard
// output and standard error as one.
func lines(t *testing.T, events ...*control.HostEvent) string {
	t.Helper()
	printed, _ := outputtest.Capture(t, func() (string, error) {
		stderr := os.Stderr
		defer func() { os.Stderr = stderr }()
		os.Stderr = os.Stdout
		out := &output.Printer{}
		for _, event := range events {
			out.Host(event)
		}
		return "", nil
	})
	return printed
}

// TestHostFollowsASession prints a line for each event of a session a person
// follows, naming a player who leaves as they were when they joined.
func TestHostFollowsASession(t *testing.T) {
	got := lines(t,
		&control.HostEvent{Body: &control.HostEvent_Ready{Ready: &control.ServerReady{Map: "dl_midtown"}}},
		&control.HostEvent{Body: &control.HostEvent_Ready{Ready: &control.ServerReady{}}},
		&control.HostEvent{Body: &control.HostEvent_Started{Started: &control.ModStarted{Mod: "arena"}}},
		&control.HostEvent{Body: &control.HostEvent_Started{Started: &control.ModStarted{Mod: "arena", Reloaded: true}}},
		&control.HostEvent{Body: &control.HostEvent_Joined{Joined: &control.PlayerJoined{Slot: 3, Name: "Ada"}}},
		&control.HostEvent{Body: &control.HostEvent_Left{Left: &control.PlayerLeft{Slot: 3}}},
		&control.HostEvent{Body: &control.HostEvent_Left{Left: &control.PlayerLeft{Slot: 3}}},
		&control.HostEvent{Body: &control.HostEvent_CommandFailed{CommandFailed: &control.CommandFailed{Line: "/hello", Reason: "no player is in the game"}}},
		&control.HostEvent{Body: &control.HostEvent_Ui{}},
	)
	const want = "  ● server ready on dl_midtown\n  ● ready\n  ✓ arena started\n  ↻ arena reloaded\n" +
		"  → Ada joined\n  ← Ada left\n  ! /hello: no player is in the game\n"
	if got != want {
		t.Errorf("printed:\n%s\nwant:\n%s", got, want)
	}
}

// TestHostSaysWhereAMessageShows names the place on the player's screen each
// kind of message takes.
func TestHostSaysWhereAMessageShows(t *testing.T) {
	for kind, want := range map[control.MessageKind]string{
		control.MessageKind_MESSAGE_KIND_CENTER:       "  [arena] the player sees mid-screen: Go!\n",
		control.MessageKind_MESSAGE_KIND_ANNOUNCEMENT: "  [arena] the player sees an announcement: Round 2: Go!\n",
		control.MessageKind_MESSAGE_KIND_CHAT:         "  [arena] the player sees in chat: Go!\n",
	} {
		message := &control.PlayerMessage{Mod: "arena", Kind: kind, Title: "Round 2", Text: "Go!"}
		if got := lines(t, &control.HostEvent{Body: &control.HostEvent_Message{Message: message}}); got != want {
			t.Errorf("%v printed %q, want %q", kind, got, want)
		}
	}
}

// TestHostAnswersAConsoleLine prints each line a mod's console showed, or why
// there is none.
func TestHostAnswersAConsoleLine(t *testing.T) {
	for _, test := range []struct {
		result *control.ModCallResult
		want   string
	}{
		{&control.ModCallResult{Payload: []byte("[1,\n 2]\n")}, "  [1,\n   2]\n"},
		{&control.ModCallResult{}, ""},
		{&control.ModCallResult{Mod: "arena", Error: "arena serves no service console"}, "  ! arena has no console; a mod written in Python has one\n"},
	} {
		if got := lines(t, &control.HostEvent{Body: &control.HostEvent_Called{Called: test.result}}); got != test.want {
			t.Errorf("%v printed %q, want %q", test.result, got, test.want)
		}
	}
}

// TestHostDescribesASlowFrame prints how long the frame took and where, with
// the project's files named from here and a deep stack cut short.
func TestHostDescribesASlowFrame(t *testing.T) {
	// Sample one stack, five calls deep.
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	frames := []*profile.StackFrame{
		{Function: "update", File: filepath.Join(dir, "src", "main.ts"), Line: 12},
		{File: "mod.js"}, {Function: "tick"}, {Function: "loop"}, {Function: "start"},
	}
	samples := &profile.StackSamples{Total: 9, Stacks: []*profile.HotStack{{Samples: 7, Frames: frames}}}

	// Print it with and without the parts that may be missing.
	for _, test := range []struct {
		report *profile.SlowFrame
		want   string
	}{
		{&profile.SlowFrame{TookMicros: 40400, HostMicros: 12500, Skipped: 2, Frames: 60, Samples: samples},
			"  ! arena: a frame took 40 ms, 13 ms of it in host calls, and the mod skipped 2 of 60 frames to repay slow ones\n" +
				"    7 of 9 samples in update (src/main.ts:12) < <anonymous> (mod.js) < tick < loop < ...\n"},
		{&profile.SlowFrame{TookMicros: 9500, HostMicros: 900}, "  ! arena: a frame took 10 ms\n"},
	} {
		slow := &control.ModSlowFrame{Mod: "arena", Report: test.report}
		if got := lines(t, &control.HostEvent{Body: &control.HostEvent_SlowFrame{SlowFrame: slow}}); got != test.want {
			t.Errorf("printed:\n%s\nwant:\n%s", got, test.want)
		}
	}
}

// TestHostNamesRefusedCalls prints the calls the host refused by their keys,
// or by the method alone when no key is known, and nothing when it refused
// none.
func TestHostNamesRefusedCalls(t *testing.T) {
	refused := func(n uint64) *profile.Counts { return &profile.Counts{Calls: 9, Refused: n} }
	calls := &control.ModCalls{Mod: "arena", Profile: &profile.CallProfile{
		Keys: []*profile.KeyCalls{
			{Method: "RunCommand", Key: "quit", Counts: refused(2)},
			{Key: "Fly", Counts: refused(1)},
			{Method: "ReadField", Key: "m_iHealth", Counts: refused(0)},
		},
		Methods: []*profile.MethodCalls{
			{Method: "RunCommand", Counts: refused(2)},
			{Method: "WriteFile", Counts: refused(3)},
			{Method: "ReadField", Counts: refused(0)},
		},
	}}
	const want = "  ! arena: the host refused RunCommand quit ×2, unknown method Fly ×1, WriteFile ×3\n"
	if got := lines(t, &control.HostEvent{Body: &control.HostEvent_Calls{Calls: calls}}); got != want {
		t.Errorf("printed %q, want %q", got, want)
	}
	if got := lines(t, &control.HostEvent{Body: &control.HostEvent_Calls{Calls: &control.ModCalls{Mod: "arena"}}}); got != "" {
		t.Errorf("no refused calls printed %q", got)
	}
}
