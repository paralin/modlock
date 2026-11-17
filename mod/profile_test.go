package mod

import (
	"encoding/json"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	wasmpb "github.com/paralin/modlock/src/wasm"
)

// profileRead calls the profiler's service with method and decodes its answer.
func profileRead(t *testing.T, method string) timings {
	t.Helper()
	reply, err := registered.Serve(&ServiceCall{Service: profileService, Method: method})
	if err != nil {
		t.Fatal(err)
	}
	var read timings
	if len(reply.GetPayload()) != 0 {
		if err := json.Unmarshal(reply.GetPayload(), &read); err != nil {
			t.Fatal(err)
		}
	}
	return read
}

// countClock counts the profiler's clock reads until the test ends.
func countClock(t *testing.T) *int {
	t.Helper()
	reads := new(int)
	held := now
	now = func() time.Time {
		*reads++
		return held()
	}
	t.Cleanup(func() { now = held })
	return reads
}

func TestProfileReportStartsWithTheMark(t *testing.T) {
	resetClock(t)
	t.Cleanup(func() { profiling = false })

	// The host turns its frame summary on only for a report that starts with
	// the library's mark.
	reply, err := registered.Serve(&ServiceCall{Service: profileService, Method: "read"})
	if err != nil {
		t.Fatal(err)
	}
	if got := string(reply.GetPayload()); !strings.HasPrefix(got, `{"modlock":1,"frames":`) {
		t.Fatalf("report %s lacks the mark", got)
	}
}

func TestProfileTimesHandlersOnlyWhenAsked(t *testing.T) {
	resetClock(t)
	t.Cleanup(func() { profiling = false })

	// Register a frame handler, a repeat and a command, each on its own line.
	frames, ticks, commands := 0, 0, 0
	_, _, line, _ := runtime.Caller(0)
	OnFrame(func(*FrameEvent) { frames++ })
	Every(10*time.Millisecond, func() { ticks++ })
	Command("go", func(Player, string) { commands++ })
	t.Cleanup(func() {
		registered.frames = registered.frames[:len(registered.frames)-1]
		sitesOf["OnFrame"] = sitesOf["OnFrame"][:len(sitesOf["OnFrame"])-1]
		delete(registered.commands, "go")
	})
	step := func(seconds float64) {
		if _, err := registered.Command(&CommandEvent{Line: "go"}); err != nil {
			t.Fatal(err)
		}
		if err := registered.Frame(&FrameEvent{TimeSeconds: seconds}); err != nil {
			t.Fatal(err)
		}
	}

	// Without the profiler nothing reads the clock.
	reads := countClock(t)
	for i := 1; i <= 5; i++ {
		step(float64(i))
	}
	if *reads != 0 || frames != 5 || commands != 5 || ticks == 0 {
		t.Fatalf("off: %d clock reads, %d frames, %d commands, %d ticks", *reads, frames, commands, ticks)
	}

	// The first read turns timing on and reports nothing yet.
	if read := profileRead(t, "read"); len(read.Sites) != 0 || read.Frames.Calls != 0 {
		t.Fatalf("first read reported %+v", read)
	}
	for i := 10; i <= 13; i++ {
		step(float64(i))
	}
	if *reads == 0 {
		t.Fatal("profiling read no clock")
	}

	// The next read has each handler's calls at the line that registered it.
	read := profileRead(t, "read")
	if read.Frames.Calls != 4 {
		t.Fatalf("frames = %+v, want 4 calls", read.Frames)
	}
	want := map[string]string{
		"OnFrame":     "profile_test.go:" + strconv.Itoa(line+1),
		"Every":       "profile_test.go:" + strconv.Itoa(line+2),
		"Command /go": "profile_test.go:" + strconv.Itoa(line+3),
	}
	for _, row := range read.Sites {
		if at, ok := want[row.Kind]; ok {
			if !strings.HasSuffix(row.At, at) || row.Calls != 4 {
				t.Errorf("%s at %s with %d calls, want %s with 4", row.Kind, row.At, row.Calls, at)
			}
			delete(want, row.Kind)
		}
	}
	if len(want) != 0 {
		t.Errorf("missing sites %v in %+v", want, read.Sites)
	}

	// Stop turns timing off again.
	profileRead(t, "stop")
	before := *reads
	step(20)
	if *reads != before {
		t.Fatalf("stopped profiler read the clock %d times", *reads-before)
	}
}

func TestProfileReplacingACommandKeepsOneSite(t *testing.T) {
	// Replace one command's handler many times from the same line.
	sites := len(profiled)
	for range 100 {
		Command("again", func(Player, string) {})
	}
	t.Cleanup(func() {
		delete(registered.commands, "again")
		delete(registered.commandSites, "again")
	})

	// The command keeps one site, and no list grows.
	if got := len(sitesOf["Command /again"]); got != 0 {
		t.Fatalf("sitesOf holds %d sites for the command, want none", got)
	}
	if got := len(profiled) - sites; got > 1 {
		t.Fatalf("profiled grew by %d sites, want at most 1", got)
	}
}

func TestProfileListsSlowEvents(t *testing.T) {
	resetClock(t)
	t.Cleanup(func() { profiling = false })

	// The profiler's clock moves only when a handler spends time.
	var fake, spend time.Duration
	base := time.Now()
	held := now
	now = func() time.Time { return base.Add(fake) }
	t.Cleanup(func() { now = held })

	// Register a frame handler and a world handler that spend it.
	_, _, line, _ := runtime.Caller(0)
	OnFrame(func(*FrameEvent) { fake += spend })
	OnWorld(func(string) { fake += spend })
	t.Cleanup(func() {
		registered.frames = registered.frames[:len(registered.frames)-1]
		registered.worlds = registered.worlds[:len(registered.worlds)-1]
		sitesOf["OnFrame"] = sitesOf["OnFrame"][:len(sitesOf["OnFrame"])-1]
		sitesOf["OnWorld"] = sitesOf["OnWorld"][:len(sitesOf["OnWorld"])-1]
	})
	serve := func(method string, event interface{ MarshalVT() ([]byte, error) }) {
		request, err := event.MarshalVT()
		if err != nil {
			t.Fatal(err)
		}
		if reply := serveProfiled(&wasmpb.Call{Method: method, Request: request}); reply.GetError() != "" {
			t.Fatal(reply.GetError())
		}
	}

	// A fast frame, a 6 ms frame, a 5 ms world and twenty more slow frames.
	profileRead(t, "read")
	serve("Frame", &FrameEvent{TimeSeconds: 1})
	spend = 6 * time.Millisecond
	serve("Frame", &FrameEvent{TimeSeconds: 2})
	spend = 5 * time.Millisecond
	serve("World", &WorldEvent{Map: "street_test"})
	spend = 7 * time.Millisecond
	for i := range 20 {
		serve("Frame", &FrameEvent{TimeSeconds: float64(3 + i)})
	}

	// The read keeps 16 events, each with its busiest handler, and counts the
	// rest.
	read := profileRead(t, "read")
	if len(read.Slow) != slowKept || read.SlowMore != 6 {
		t.Fatalf("listed %d slow events and %d more, want %d and 6", len(read.Slow), read.SlowMore, slowKept)
	}
	frame, world := read.Slow[0], read.Slow[1]
	if frame.Event != "Frame" || frame.Ms != 6 || frame.Kind != "OnFrame" || frame.SiteMs != 6 ||
		!strings.HasSuffix(frame.At, "profile_test.go:"+strconv.Itoa(line+1)) {
		t.Errorf("first slow event %+v", frame)
	}
	if world.Event != "World" || world.Ms != 5 || world.Kind != "OnWorld" ||
		!strings.HasSuffix(world.At, "profile_test.go:"+strconv.Itoa(line+2)) {
		t.Errorf("second slow event %+v", world)
	}
	if read.Frames.Over != 21 {
		t.Errorf("%d frames over 4 ms, want 21", read.Frames.Over)
	}

	// The next read starts afresh.
	if again := profileRead(t, "read"); len(again.Slow) != 0 || again.SlowMore != 0 {
		t.Errorf("listed the slow events twice: %+v", again.Slow)
	}
}

func TestProfileOffLooksNothingUp(t *testing.T) {
	// Load the mod, then swap in empty site tables, which a lookup that misses
	// would fill.
	resetClock(t)
	frame(1)
	heldProfiled, heldByKey := profiled, sitesByKey
	profiled, sitesByKey = nil, map[string]*site{}
	t.Cleanup(func() { profiled, sitesByKey = heldProfiled, heldByKey })

	// Make each kind of timer, as a loaded mod does each frame.
	for range 3 {
		After(time.Minute, func() {})
		Every(time.Minute, func() {})
		Sequence(func(int) (time.Duration, bool) { return time.Minute, true })
	}
	if len(sitesByKey) != 0 || len(profiled) != 0 {
		t.Fatalf("making timers while not profiling looked up %d sites", len(sitesByKey))
	}

	// A modifier event of a long name, which no handler takes, allocates no
	// kind for the profiler.
	event := &ModifierFiredEvent{Name: "modifier_event_with_a_long_name_for_the_test"}
	if allocs := testing.AllocsPerRun(100, func() {
		if err := registered.ModifierFired(event); err != nil {
			t.Fatal(err)
		}
	}); allocs != 0 {
		t.Fatalf("a modifier event while not profiling allocated %v times", allocs)
	}
}

func TestProfileOffCommandFindsNoSite(t *testing.T) {
	// Load a mod with a command.
	resetClock(t)
	frame(1)
	runs := 0
	Command("offsite", func(Player, string) { runs++ })
	at := registered.commandSites["offsite"]
	t.Cleanup(func() {
		profiling = false
		delete(registered.commands, "offsite")
		delete(registered.commandSites, "offsite")
	})

	// A command typed while nobody profiles looks up no site, so it runs
	// untimed even when profiling starts before its frame.
	if _, err := registered.Command(&CommandEvent{Line: "offsite"}); err != nil {
		t.Fatal(err)
	}
	profiling = true
	frame(2)
	if runs != 1 || at.calls != 0 {
		t.Fatalf("ran %d times and timed %d, want 1 untimed run", runs, at.calls)
	}
}

func TestProfileOffReplacingACommandReadsNoStack(t *testing.T) {
	// Register a command once, which records its line.
	Command("replaced", replacedCommand)
	t.Cleanup(func() {
		delete(registered.commands, "replaced")
		delete(registered.commandSites, "replaced")
	})
	at := registered.commandSites["replaced"]

	// Replacing it, as a mod may each frame, allocates no key and no
	// location and keeps the first site.
	if allocs := testing.AllocsPerRun(100, func() { Command("replaced", replacedCommand) }); allocs != 0 {
		t.Fatalf("replacing a command allocated %v times", allocs)
	}
	if registered.commandSites["replaced"] != at {
		t.Fatal("replacing a command changed its site")
	}
}

// replacedCommand is a command handler that does nothing.
func replacedCommand(Player, string) {}

func TestProfileSiteTableIsBounded(t *testing.T) {
	// Start from empty site tables.
	heldProfiled, heldByKey, heldOverflow := profiled, sitesByKey, overflowSite
	profiled, sitesByKey, overflowSite = nil, map[string]*site{}, nil
	t.Cleanup(func() { profiled, sitesByKey, overflowSite = heldProfiled, heldByKey, heldOverflow })

	// A long name keeps its first nameBytes bytes, in whole characters.
	long := strings.Repeat("é", 200)
	first := siteAt(strings.Repeat("x", 500), long)
	if first.kind != strings.Repeat("x", nameBytes) || first.at != strings.Repeat("é", nameBytes/2) {
		t.Fatalf("kept a site of %d and %d bytes", len(first.kind), len(first.at))
	}

	// A thousand commands of distinct names and a thousand distinct sites
	// leave the table at its limit and one overflow site, which every site
	// past the limit shares.
	for i := range 1000 {
		name := strconv.Itoa(i) + long
		Command(name, func(Player, string) {})
		t.Cleanup(func() {
			delete(registered.commands, name)
			delete(registered.commandSites, name)
		})
	}
	if len(profiled) != sitesKept+1 {
		t.Fatalf("held %d sites after the commands, want %d", len(profiled), sitesKept+1)
	}
	for i := range 1000 {
		siteAt("kind "+strconv.Itoa(i), long+":"+strconv.Itoa(i))
	}
	if len(profiled) != sitesKept+1 || len(sitesByKey) != sitesKept {
		t.Fatalf("held %d sites and %d keys, want %d and %d", len(profiled), len(sitesByKey), sitesKept+1, sitesKept)
	}
	if siteAt("new kind", "new place") != overflowSite || siteAt(strings.Repeat("x", 500), long) != first {
		t.Fatal("a site past the limit is not the overflow site")
	}
}
