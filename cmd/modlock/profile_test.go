package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	modcli "github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/sandbox"
	"github.com/paralin/modlock/src/host_app/control"
)

// buildProfiled builds the test mod that spends known time in its handlers,
// and returns its build directory.
func buildProfiled(t *testing.T) string {
	t.Helper()
	dist := t.TempDir()
	cmd := exec.Command("go", "build", "-buildmode=c-shared", "-o", filepath.Join(dist, "mod.wasm"), "./testdata/profiled")
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build the mod: %v\n%s", err, out)
	}
	manifest := `{"slug": "profiled", "version": "0.1.0", "runtime": "RUNTIME_WASM", "entry": "mod.wasm"}`
	if err := os.WriteFile(filepath.Join(dist, "mod.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	return dist
}

// runProfiled runs the profiled mod in the sandbox for about seconds,
// reading its timings every half second, and returns the profiler, the host
// events it passed on and its warnings.
func runProfiled(t *testing.T, seconds int) (*profiler, []*control.HostEvent, []string) {
	t.Helper()
	dist := buildProfiled(t)
	prof := newProfiler(&printer{}, []string{dist}, true)
	var warnings []string
	prof.say = func(text string) { warnings = append(warnings, text) }
	passed := make(chan *control.HostEvent, 1024)
	started := make(chan string, 1)
	ctx := context.Background()
	box := sandbox.Start(ctx, sandbox.Config{
		Mods: []string{dist},
		Events: prof.follow(func(event *control.HostEvent) {
			if event.GetStarted() != nil || event.GetFailed() != nil {
				select {
				case started <- event.GetFailed().GetError():
				default:
				}
			}
			passed <- event
		}),
	})
	defer box.Stop()

	// Time the mod from its start, which a loaded machine delays.
	select {
	case failure := <-started:
		if failure != "" {
			t.Fatalf("the mod failed: %s", failure)
		}
	case <-time.After(time.Minute):
		t.Fatal("the mod did not start in a minute")
	}
	for range seconds * 2 {
		time.Sleep(500 * time.Millisecond)
		prof.poll(ctx, box)
	}
	time.Sleep(500 * time.Millisecond)
	box.Stop()
	if err := box.Wait(); err != nil {
		t.Fatal(err)
	}
	close(passed)
	var events []*control.HostEvent
	for event := range passed {
		events = append(events, event)
	}
	return prof, events, warnings
}

func TestProfilerTimesEachHandler(t *testing.T) {
	prof, events, warnings := runProfiled(t, 3)

	// The profiler's own results stay out of the session's events.
	for _, event := range events {
		if called := event.GetCalled(); called != nil {
			t.Errorf("passed on the profiler's result %v", called)
		}
	}

	// The table names each handler by its line, with the frame time it spent.
	taken := prof.take(3 * time.Second)
	if len(taken) != 1 {
		t.Fatalf("took %d mods' timings, want 1", len(taken))
	}
	timings := taken[0]
	t.Log("\n" + strings.Join(timingTable(timings), "\n"))
	frames := timings.GetFrames()
	if frames.GetCalls() < 10 {
		t.Fatalf("counted %d frames in 3 s", frames.GetCalls())
	}
	if mean := frames.GetTotalMs() / float64(frames.GetCalls()); mean < 2 {
		t.Errorf("mean frame %.2f ms, want at least the 2 ms the handler spins", mean)
	}
	want := map[string]string{"OnFrame": "testdata/profiled/main.go:23", "Every": "testdata/profiled/main.go:31"}
	for _, handler := range timings.GetHandlers() {
		if at, ok := want[handler.GetKind()]; ok {
			if got := handlerName(handler); !strings.HasSuffix(got, at) {
				t.Errorf("%s named %q, want it at %s", handler.GetKind(), got, at)
			}
			delete(want, handler.GetKind())
		}
	}
	if len(want) != 0 {
		t.Errorf("no timings for %v", want)
	}
	if first := timings.GetHandlers()[0]; first.GetKind() != "OnFrame" || first.GetOver() == 0 {
		t.Errorf("the slowest handler is %s with %d runs over 4 ms, want OnFrame with its 6 ms frames", first.GetKind(), first.GetOver())
	}

	// The first 6 ms frame warned at once, naming its handler, and no handler
	// warned twice. On a loaded machine the 1 ms timer may pass 4 ms too.
	t.Log("\n" + strings.Join(warnings, "\n"))
	named := map[string]bool{}
	for _, warning := range warnings {
		handler := warning[strings.LastIndex(warning, " in ")+1:]
		if !strings.HasPrefix(warning, "profiled: a frame took") || named[handler] {
			t.Errorf("warned %q, want one frame warning for each handler", warnings)
		}
		named[handler] = true
	}
	onFrame := false
	for handler := range named {
		onFrame = onFrame || strings.HasPrefix(handler, "in OnFrame ") && strings.HasSuffix(handler, "testdata/profiled/main.go:23")
	}
	if !onFrame {
		t.Errorf("warned %q, want a frame warning naming OnFrame at main.go:23", warnings)
	}

	// A period's timings go once.
	if again := prof.take(3 * time.Second); len(again) != 0 {
		t.Errorf("took the timings twice: %v", again)
	}
}

func TestCheckSpeedWarnsOfASlowMod(t *testing.T) {
	// The profiled mod spends 2 ms a frame and 6 ms every 30th.
	warnings := checkSpeed(context.Background(), buildProfiled(t), nil)
	t.Log(strings.Join(warnings, "\n"))
	if len(warnings) != 1 || !strings.HasPrefix(warnings[0], "profiled spent ") ||
		!strings.Contains(warnings[0], "run modlock dev to find the slow handler") {
		t.Fatalf("warned %q", warnings)
	}
}

func TestProfilerSkipsAModWithoutIt(t *testing.T) {
	prof := newProfiler(&printer{}, nil, false)
	passed := 0
	follow := prof.follow(func(*control.HostEvent) { passed++ })
	follow(&control.HostEvent{Body: &control.HostEvent_Started{Started: &control.ModStarted{Mod: "old"}}})
	follow(&control.HostEvent{Body: &control.HostEvent_Called{Called: &control.ModCallResult{
		Id: profileCallPrefix + "1", Mod: "old", Error: "the mod serves no service modlock.profile",
	}}})
	if passed != 1 {
		t.Fatalf("passed %d events, want only the start", passed)
	}
	calls := 0
	prof.poll(context.Background(), callCounter(func() { calls++ }))
	if calls != 0 {
		t.Fatalf("polled a mod without a profiler %d times", calls)
	}

	// A rebuild may bring one, so a restart polls again.
	follow(&control.HostEvent{Body: &control.HostEvent_Started{Started: &control.ModStarted{Mod: "old", Reloaded: true}}})
	prof.poll(context.Background(), callCounter(func() { calls++ }))
	if calls != 1 {
		t.Fatalf("polled the restarted mod %d times, want 1", calls)
	}
}

func TestProfilerStopsTheModsWhenItEnds(t *testing.T) {
	// Follow one mod, then end the session before the first read.
	prof := newProfiler(&printer{}, nil, false)
	prof.started("timed")
	var sent []*control.ModCall
	var live []bool
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	prof.run(ctx, callRecorder(func(ctx context.Context, call *control.ModCall) {
		sent = append(sent, call)
		live = append(live, ctx.Err() == nil)
	}))

	// The profiler told the mod to stop, on a context still open.
	if len(sent) != 1 || sent[0].GetMod() != "timed" || sent[0].GetMethod() != "stop" || !live[0] {
		t.Fatalf("sent %v on live contexts %v, want one stop to timed", sent, live)
	}
}

func TestProfilerWarnsOnceThenFolds(t *testing.T) {
	// Collect the warnings of a profiler following one mod.
	prof := newProfiler(&printer{}, nil, false)
	var said []string
	prof.say = func(text string) { said = append(said, text) }
	follow := prof.follow(func(*control.HostEvent) {})
	start := func() {
		follow(&control.HostEvent{Body: &control.HostEvent_Started{Started: &control.ModStarted{Mod: "bounty"}}})
	}
	reads := 0
	answer := func(read timingRead) {
		payload, err := json.Marshal(read)
		if err != nil {
			t.Fatal(err)
		}
		reads++
		follow(&control.HostEvent{Body: &control.HostEvent_Called{Called: &control.ModCallResult{
			Id: profileCallPrefix + fmt.Sprint(reads), Mod: "bounty", Payload: payload,
		}}})
	}
	slowFrames := func(n int, ms float64) timingRead {
		var read timingRead
		for range n {
			read.Slow = append(read.Slow, slowRead{Event: "Frame", Ms: ms, Kind: "onFrame", At: "/a/bots.go:40", SiteMs: ms - 0.5})
		}
		return read
	}
	start()

	// A mod slow every frame for a period warns once, at the first.
	first := slowFrames(16, 6)
	first.SlowMore = 30
	answer(first)
	answer(slowFrames(16, 9))
	if len(said) != 1 || said[0] != "bounty: a frame took 6.00 ms, more than the 4 ms a mod may spend of a server frame; 5.50 ms of it in onFrame /a/bots.go:40" {
		t.Fatalf("warned %q", said)
	}

	// The period's end folds the repeats into one line, and then has none.
	prof.warnFolded()
	if len(said) != 2 || said[1] != "bounty: 61 more events took more than 4 ms in 10 s, the slowest 9.00 ms in onFrame /a/bots.go:40" {
		t.Fatalf("folded into %q", said[1:])
	}
	prof.warnFolded()
	if len(said) != 2 {
		t.Fatalf("folded an empty period into %q", said[2:])
	}

	// Another event warns at once; a restart warns afresh.
	answer(timingRead{Slow: []slowRead{{Event: "Damage", Ms: 4.5}}})
	answer(slowFrames(1, 7))
	start()
	answer(slowFrames(1, 7))
	want := []string{
		"bounty: a Damage event took 4.50 ms, more than the 4 ms a mod may spend of a server frame",
		"bounty: a frame took 7.00 ms, more than the 4 ms a mod may spend of a server frame; 6.50 ms of it in onFrame /a/bots.go:40",
	}
	if len(said) != 4 || said[2] != want[0] || said[3] != want[1] {
		t.Fatalf("warned %q, want %q", said[2:], want)
	}
}

func TestProfilerBoundsWhatAModHolds(t *testing.T) {
	// Follow one mod that names a new slow event and a new handler at each
	// read, and runs no frame.
	prof := newProfiler(&printer{}, nil, false)
	said := 0
	prof.say = func(string) { said++ }
	follow := prof.follow(func(*control.HostEvent) {})
	follow(&control.HostEvent{Body: &control.HostEvent_Started{Started: &control.ModStarted{Mod: "bounty"}}})
	for read := range 1000 {
		payload, err := json.Marshal(timingRead{
			Sites: []timingRow{{Kind: "onFrame", At: fmt.Sprintf("/a/bots.go:%d", read)}},
			Slow:  []slowRead{{Event: fmt.Sprintf("Event%d", read), Ms: 5}},
		})
		if err != nil {
			t.Fatal(err)
		}
		follow(&control.HostEvent{Body: &control.HostEvent_Called{Called: &control.ModCallResult{
			Id: profileCallPrefix + fmt.Sprint(read), Mod: "bounty", Payload: payload,
		}}})
		if read%100 == 99 {
			prof.take(10 * time.Second)
		}
	}

	// It is warned of at most maxWarned, the rest fold, and a report drops
	// its sites.
	held := prof.mods["bounty"]
	if said != maxWarned || len(held.warned) != maxWarned {
		t.Fatalf("warned %d times and holds %d warnings, want %d", said, len(held.warned), maxWarned)
	}
	if held.folded.count != 1000-maxWarned {
		t.Fatalf("folded %d events, want %d", held.folded.count, 1000-maxWarned)
	}
	if len(held.sites) != 0 || len(held.order) != 0 {
		t.Fatalf("holds %d sites after the last report, want none", len(held.sites))
	}
}

func TestProfilerBoundsTheSitesOfAReport(t *testing.T) {
	// Follow one mod whose replies, within one period, name three times
	// maxReportSites handlers.
	prof := newProfiler(&printer{}, nil, false)
	follow := prof.follow(func(*control.HostEvent) {})
	follow(&control.HostEvent{Body: &control.HostEvent_Started{Started: &control.ModStarted{Mod: "bounty"}}})
	for read := range 3 {
		sites := make([]timingRow, maxReportSites)
		for i := range sites {
			sites[i] = timingRow{Kind: "command /c" + fmt.Sprint(read*maxReportSites+i), Calls: 1, Ms: 1}
		}
		payload, err := json.Marshal(timingRead{Frames: timingRow{Calls: 1}, Sites: sites})
		if err != nil {
			t.Fatal(err)
		}
		follow(&control.HostEvent{Body: &control.HostEvent_Called{Called: &control.ModCallResult{
			Id: profileCallPrefix + fmt.Sprint(read), Mod: "bounty", Payload: payload,
		}}})
	}

	// The period holds maxReportSites handlers and the other row, which
	// counts the rest's calls.
	held := prof.mods["bounty"]
	if len(held.sites) != maxReportSites+1 || len(held.order) != maxReportSites+1 {
		t.Fatalf("holds %d sites in %d keys, want %d", len(held.sites), len(held.order), maxReportSites+1)
	}
	if other := held.sites[otherSite]; other == nil || other.Calls != 2*maxReportSites {
		t.Fatalf("other row %+v, want %d calls", other, 2*maxReportSites)
	}
	taken := prof.take(10 * time.Second)
	if len(taken) != 1 || len(taken[0].GetHandlers()) != maxReportSites+1 {
		t.Fatalf("reported %d mods", len(taken))
	}
}

func TestTimingTableAndLocations(t *testing.T) {
	if file, line := locateSite("", "/a/b/main.go:12"); file != "/a/b/main.go" || line != 12 {
		t.Errorf("Go location split as %s:%d", file, line)
	}
	if file, line := locateSite("", "mod.js:3:9"); file != "mod.js" || line != 3 {
		t.Errorf("unmapped bundle location split as %s:%d", file, line)
	}
	if file, line := locateSite("", ""); file != "" || line != 0 {
		t.Errorf("empty location split as %q:%d", file, line)
	}
	table := timingTable(&modcli.ModTimings{
		Mod: "bounty", Seconds: 10,
		Frames:   &modcli.HandlerTiming{Kind: "frame", Calls: 600, TotalMs: 1740, MaxMs: 11.2, Over: 21},
		Handlers: []*modcli.HandlerTiming{{Kind: "onFrame", File: "src/bots.ts", Line: 40, Calls: 600, TotalMs: 1104, MaxMs: 9.7, Over: 21}},
	})
	if !strings.HasPrefix(table[0], "bounty  10 s, 600 frames: mean 2.90 ms, max 11.20 ms, 21 over 4 ms") ||
		!strings.Contains(table[2], "onFrame src/bots.ts:40") || !strings.HasSuffix(table[2], "21") {
		t.Errorf("table:\n%s", strings.Join(table, "\n"))
	}
}

// callCounter is a server whose Call runs counted.
type callCounter func()

func (c callCounter) Reload(context.Context, string) error { return nil }
func (c callCounter) Call(context.Context, *control.ModCall) error {
	c()
	return nil
}
func (c callCounter) Wait() error { return nil }
func (c callCounter) Stop()       {}

// callRecorder is a server whose Call runs recorded with its context.
type callRecorder func(context.Context, *control.ModCall)

func (c callRecorder) Reload(context.Context, string) error { return nil }
func (c callRecorder) Call(ctx context.Context, call *control.ModCall) error {
	c(ctx, call)
	return nil
}
func (c callRecorder) Wait() error { return nil }
func (c callRecorder) Stop()       {}
