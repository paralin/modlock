package sandbox

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"time"

	"github.com/paralin/modlock/sandbox/hostcall"
	"github.com/paralin/modlock/src/wasm"
	"github.com/paralin/modlock/src/wasm/players"
	"github.com/tetratelabs/wazero"
)

// twinEpoch is the time a Twin's clock starts at.
var twinEpoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// twinBudget bounds each build's initialization and each event in a Twin. A
// Twin compares what the builds do, not how fast, and QuickJS runs a heavy
// Start several times slower than WebAssembly, slower still on a loaded
// machine, so the host's budgets would stop the reference where the host
// would run the candidate in time. The budget still stops a runaway loop.
const twinBudget = time.Minute

// TwinBuild is one build of a mod that a Twin runs.
type TwinBuild struct {
	// Module is the build's WebAssembly module, which for a script is the
	// interpreter.
	Module []byte
	// Source is the script the interpreter runs, or nil for a compiled mod.
	Source []byte
}

// Twin runs two builds of one mod in lockstep, a reference and a candidate,
// and reports the first event on which they differ. A mod's only inputs are
// its events, the replies to its host calls, the clocks and random_get, and
// its only effects are its host calls and its event replies, so two builds
// behave the same exactly when, fed the same inputs, they make the same calls
// and the same replies. The Twin feeds both the same inputs: one clock that
// moves only between events, one stream of random bytes each from one seed,
// and for each of the candidate's calls the reply the reference got to the
// equal call.
//
// Each event goes to the reference first, recording its calls, then to the
// candidate, so a Twin holds one event's calls and takes twice its time.
//
// The candidate loads during the first event, after the reference has run it:
// a module's initialization runs its top level, which QuickJS runs inside
// Start, so the calls the top level makes belong to that event's comparison.
//
// A line a build writes to its standard output counts as a Log call, as the
// sandbox logs both alike: QuickJS's console makes Log calls, while a scriptc
// module's console writes its standard output.
//
// Two scripts compare their Log calls without the text. A line may hold an
// error's stack, whose positions and names belong to the bundle and not to the
// mod.
type Twin struct {
	// sources holds the scripts the reference and the candidate run.
	sources [2][]byte
	// reference is the build whose behavior is the oracle.
	reference *Mod
	// candidate is the build checked against it, nil until the first event
	// loads it.
	candidate *Mod
	// load loads the candidate.
	load func(context.Context) (*Mod, error)
	// answer replies to the reference's calls.
	answer func(*wasm.Call) *wasm.Reply
	// now is the clock both builds read.
	now time.Time
	// events counts the events delivered.
	events int
	// recorded holds the reference's calls for the current event.
	recorded []twinCall
	// taken marks each recorded call whose reply the candidate took.
	taken []bool
	// made holds the candidate's calls for the current event.
	made []*wasm.Call
}

// twinCall is one host call the reference made and the reply it got.
type twinCall struct {
	// call is the call.
	call *wasm.Call
	// reply is the answer the reference got.
	reply *wasm.Reply
}

// NewTwin loads the reference's module and keeps the candidate's for the first
// event to load. answer replies to the reference's calls, or is nil to answer
// each empty, as the sandbox does; cache keeps compiled modules, or is nil.
func NewTwin(ctx context.Context, reference, candidate TwinBuild, answer func(*wasm.Call) *wasm.Reply, cache wazero.CompilationCache) (*Twin, error) {
	// Hold the clock and the replies both builds read.
	t := &Twin{sources: [2][]byte{reference.Source, candidate.Source}, answer: answer, now: twinEpoch}
	if t.answer == nil {
		t.answer = func(*wasm.Call) *wasm.Reply { return &wasm.Reply{} }
	}

	// scriptc's Date.now adds nanoseconds in floating point and rounds up in
	// the last fraction of a microsecond before a millisecond, which frame
	// steps of 1/60 s hit every time, so the clock reads whole milliseconds.
	clock := func() time.Time { return t.now.Truncate(time.Millisecond) }
	var seed [32]byte
	options := func(calls func(*wasm.Call) *wasm.Reply) Options {
		return Options{Calls: calls, Output: logLines(calls), Cache: cache, Clock: clock, Random: rand.NewChaCha8(seed), Budget: twinBudget}
	}

	// Load the reference, which records its calls; the first event loads the
	// candidate.
	var err error
	t.reference, err = Load(ctx, reference.Module, options(t.record))
	if err != nil {
		return nil, err
	}
	t.load = func(ctx context.Context) (*Mod, error) {
		return Load(ctx, candidate.Module, options(t.replay))
	}
	return t, nil
}

// Advance moves both builds' clock forward by d.
func (t *Twin) Advance(d time.Duration) {
	t.now = t.now.Add(d)
}

// Deliver gives the event to both builds and decodes the reference's answer
// into response, which is nil for a method that answers nothing. It returns a
// *Divergence when the builds' calls, answers or failures differ, and
// otherwise the reference's own error.
func (t *Twin) Deliver(ctx context.Context, method string, request, response hostcall.Message) error {
	return t.deliver(ctx, method, request, request, response)
}

// start starts both builds, each with its own script, and decodes the
// reference's answer into wants.
func (t *Twin) start(ctx context.Context, wants *wasm.StartResult) error {
	return t.deliver(ctx, "Start", &wasm.StartEvent{Source: t.sources[0]}, &wasm.StartEvent{Source: t.sources[1]}, wants)
}

// deliver is Deliver with a request for each build.
func (t *Twin) deliver(ctx context.Context, method string, refRequest, candRequest, response hostcall.Message) error {
	// Run the event on the reference, then on the candidate. The first event
	// also compares the calls each build made while it loaded.
	if t.events > 0 {
		t.recorded, t.taken, t.made = t.recorded[:0], t.taken[:0], t.made[:0]
	}
	t.events++
	var refAnswer, candAnswer raw
	refErr := t.reference.Deliver(ctx, method, refRequest, &refAnswer)
	if t.candidate == nil {
		candidate, err := t.load(ctx)
		if err != nil {
			return err
		}
		t.candidate = candidate
	}
	candErr := t.candidate.Deliver(ctx, method, candRequest, &candAnswer)

	// Decode the reference's answer, which a pair that plays on past a
	// difference goes by.
	if refErr == nil && response != nil {
		if err := response.UnmarshalVT(refAnswer); err != nil {
			return err
		}
	}

	// Compare their calls, then whether each failed, then their answers.
	divergence := func(reference, candidate string) error {
		parted := &Divergence{Event: t.events, Method: method, Reference: reference, Candidate: candidate}
		parted.Uncalled = t.uncalled()
		parted.Failed = refErr == nil && candErr != nil
		if method == "Start" && refErr == nil && candErr == nil {
			parted.Unheard = unheard(refAnswer, candAnswer)
		}
		return parted
	}
	if reference, candidate, ok := t.compare(); !ok {
		// A build that failed mid-event stops calling, so name its failure
		// beside the calls it left out.
		if refErr != nil {
			reference += " and then " + outcome(refErr)
		}
		if candErr != nil {
			candidate += " and then " + outcome(candErr)
		}
		return divergence(reference, candidate)
	}
	if (refErr == nil) != (candErr == nil) {
		return divergence(outcome(refErr), outcome(candErr))
	}
	if !bytes.Equal(refAnswer, candAnswer) {
		return divergence(fmt.Sprintf("answered %d bytes %x", len(refAnswer), refAnswer), fmt.Sprintf("answered %d bytes %x", len(candAnswer), candAnswer))
	}
	return refErr
}

// Stopped reports whether a trap or an exhausted budget stopped either build.
func (t *Twin) Stopped() bool {
	return t.reference.Stopped() || t.candidate != nil && t.candidate.Stopped()
}

// Close stops both builds.
func (t *Twin) Close(ctx context.Context) error {
	if t.candidate == nil {
		return t.reference.Close(ctx)
	}
	return errors.Join(t.reference.Close(ctx), t.candidate.Close(ctx))
}

// Play gives the pair what a sandbox session gives a mod: Start with its
// script, its players, the world named mapName, then frames frames of the
// frame clock when the mod asks for frames. It ignores the reference's own
// errors, as a session logs them and plays on.
//
// It stops at the first divergence and returns it. Two scripts play on past
// one that loses nothing, since minifying a script changes the names it can
// send, and Play returns the first that loses something, or else the first.
func (t *Twin) Play(ctx context.Context, mapName string, frames int) error {
	// Keep the divergence to return, and say when to stop there.
	var kept error
	parted := func(err error) bool {
		var divergence *Divergence
		if !errors.As(err, &divergence) {
			return false
		}
		if kept == nil || divergence.Loses() {
			kept = err
		}
		return divergence.Loses() || !t.scripts()
	}

	// Start the pair and report its player, as Sandbox.start does.
	wants := &wasm.StartResult{}
	if parted(t.start(ctx, wants)) {
		return kept
	}
	if parted(t.Deliver(ctx, "PlayersChanged", &players.PlayersChangedEvent{Players: []*players.Connection{player}}, nil)) {
		return kept
	}
	if wants.GetJoins() {
		if parted(t.Deliver(ctx, "PlayerJoined", &players.PlayerJoinedEvent{Connection: player}, nil)) {
			return kept
		}
	}
	if parted(t.Deliver(ctx, "World", &wasm.WorldEvent{Map: mapName}, nil)) {
		return kept
	}

	// Run the frames while both builds run.
	for tick := uint64(1); wants.GetFrames() && tick <= uint64(frames) && !t.Stopped(); tick++ {
		t.Advance(frameInterval)
		event := &wasm.FrameEvent{Tick: tick, TimeSeconds: float64(tick) * frameInterval.Seconds()}
		if parted(t.Deliver(ctx, "Frame", event, nil)) {
			return kept
		}
	}
	return kept
}

// scripts reports whether both builds are scripts.
func (t *Twin) scripts() bool {
	return t.sources[0] != nil && t.sources[1] != nil
}

// Events counts the events delivered so far.
func (t *Twin) Events() int {
	return t.events
}

// logLines passes each line a build writes to its standard output to calls as
// a Log call.
func logLines(calls func(*wasm.Call) *wasm.Reply) *lines {
	return &lines{write: func(line string) {
		request, _ := (&wasm.LogRequest{Message: line}).MarshalVT()
		calls(&wasm.Call{Method: "Log", Request: request})
	}}
}

// record answers one of the reference's calls and keeps it.
func (t *Twin) record(call *wasm.Call) *wasm.Reply {
	reply := t.answer(call)
	t.recorded = append(t.recorded, twinCall{call: call, reply: reply})
	t.taken = append(t.taken, false)
	return reply
}

// replay answers one of the candidate's calls with the reply of the first
// equal reference call it has not taken yet, so a call made out of order still
// gets its reply, and keeps it. A call the reference never made answers empty;
// compare reports it once the event ends.
func (t *Twin) replay(call *wasm.Call) *wasm.Reply {
	t.made = append(t.made, call)
	for i, want := range t.recorded {
		if !t.taken[i] && t.sameCall(want.call, call) {
			t.taken[i] = true
			return want.reply
		}
	}
	return &wasm.Reply{}
}

// compare walks the event's calls in order and describes the first place the
// two lists part, or reports ok when they match. A run of consecutive
// ServerCommand calls compares as a multiset: a mod applies a set of console
// variables by iterating an object, whose key order scriptc does not keep,
// and the game applies them all before its next frame either way.
func (t *Twin) compare() (reference, candidate string, ok bool) {
	i, j := 0, 0
	for i < len(t.recorded) && j < len(t.made) {
		// Compare a run of server commands as a multiset.
		if t.recorded[i].call.GetMethod() == "ServerCommand" && t.made[j].GetMethod() == "ServerCommand" {
			endI, endJ := i, j
			for endI < len(t.recorded) && t.recorded[endI].call.GetMethod() == "ServerCommand" {
				endI++
			}
			for endJ < len(t.made) && t.made[endJ].GetMethod() == "ServerCommand" {
				endJ++
			}
			refRun := make([]*wasm.Call, 0, endI-i)
			for _, c := range t.recorded[i:endI] {
				refRun = append(refRun, c.call)
			}
			if reference, candidate, ok := sameCommands(refRun, t.made[j:endJ]); !ok {
				return reference, candidate, false
			}
			i, j = endI, endJ
			continue
		}

		// Compare one call.
		if !t.sameCall(t.recorded[i].call, t.made[j]) {
			return "calls " + describe(t.recorded[i].call), "calls " + describe(t.made[j]), false
		}
		i, j = i+1, j+1
	}

	// Report a call only one build made.
	switch {
	case i < len(t.recorded):
		return "calls " + describe(t.recorded[i].call), "calls nothing more", false
	case j < len(t.made):
		return "calls nothing more", "calls " + describe(t.made[j]), false
	}
	return "", "", true
}

// sameCommands compares two runs of ServerCommand calls as multisets and
// describes the first command that each run alone holds.
func sameCommands(reference, candidate []*wasm.Call) (string, string, bool) {
	// Count the reference's commands, then take away the candidate's.
	counts := make(map[string]int, len(reference))
	for _, c := range reference {
		counts[string(c.GetRequest())]++
	}
	var added, left *wasm.Call
	for _, c := range candidate {
		if counts[string(c.GetRequest())] == 0 {
			added = cmp.Or(added, c)
			continue
		}
		counts[string(c.GetRequest())]--
	}
	for _, c := range reference {
		if counts[string(c.GetRequest())] > 0 {
			left = c
			break
		}
	}

	// Describe a command changed, added or left out.
	switch {
	case left != nil && added != nil:
		return "sends " + describe(left), "sends " + describe(added), false
	case added != nil:
		return fmt.Sprintf("sends %d server commands", len(reference)), "sends " + describe(added), false
	case left != nil:
		return "sends " + describe(left), fmt.Sprintf("sends %d server commands without it", len(candidate)), false
	}
	return "", "", true
}

// sameCall reports whether two calls have the same method and request bytes.
// Two scripts' Log calls match whatever their text.
func (t *Twin) sameCall(a, b *wasm.Call) bool {
	if a.GetMethod() != b.GetMethod() {
		return false
	}
	return t.scripts() && a.GetMethod() == "Log" || bytes.Equal(a.GetRequest(), b.GetRequest())
}

// uncalled names the methods that the candidate called fewer times than the
// reference in this event, in the order the reference first called them.
func (t *Twin) uncalled() []string {
	// Count what the candidate made against what the reference did.
	missing := make(map[string]int)
	var methods []string
	for _, want := range t.recorded {
		method := want.call.GetMethod()
		if missing[method] == 0 {
			methods = append(methods, method)
		}
		missing[method]++
	}
	for _, call := range t.made {
		missing[call.GetMethod()]--
	}
	return slices.DeleteFunc(methods, func(method string) bool { return missing[method] <= 0 })
}

// unheard names the events that the reference's answer to Start asks for and
// the candidate's does not.
func unheard(reference, candidate raw) []string {
	// Decode both answers.
	want, got := &wasm.StartResult{}, &wasm.StartResult{}
	if want.UnmarshalVT(reference) != nil || got.UnmarshalVT(candidate) != nil {
		return nil
	}

	// Name each event only the reference asks for.
	var names []string
	for _, event := range []struct {
		name      string
		want, got bool
	}{
		{"frame", want.GetFrames(), got.GetFrames()},
		{"damage", want.GetDamage(), got.GetDamage()},
		{"damaged", want.GetDamaged(), got.GetDamaged()},
		{"chat", want.GetChat(), got.GetChat()},
		{"join and leave", want.GetJoins(), got.GetJoins()},
		{"cast", want.GetCasts(), got.GetCasts()},
		{"kill", want.GetKills(), got.GetKills()},
		{"heal", want.GetHeals(), got.GetHeals()},
		{"level", want.GetLevels(), got.GetLevels()},
		{"melee", want.GetMelees(), got.GetMelees()},
		{"parry", want.GetParries(), got.GetParries()},
		{"ping", want.GetPings(), got.GetPings()},
	} {
		if event.want && !event.got {
			names = append(names, event.name)
		}
	}
	for _, name := range want.GetModifierEvents() {
		if !slices.Contains(got.GetModifierEvents(), name) {
			names = append(names, name)
		}
	}
	return names
}

// describe prints a call: as text for a Log line or a server command, and
// otherwise its method and the start of its request.
func describe(call *wasm.Call) string {
	switch call.GetMethod() {
	case "Log":
		line := &wasm.LogRequest{}
		if line.UnmarshalVT(call.GetRequest()) == nil {
			return "Log " + strconv.Quote(line.GetMessage())
		}
	case "ServerCommand":
		command := &wasm.ServerCommandRequest{}
		if command.UnmarshalVT(call.GetRequest()) == nil {
			return "ServerCommand " + strconv.Quote(command.GetCommand())
		}
	}
	request := call.GetRequest()
	return fmt.Sprintf("%s with %d bytes %x", call.GetMethod(), len(request), request[:min(len(request), 32)])
}

// outcome describes how an event ended.
func outcome(err error) string {
	if err == nil {
		return "succeeds"
	}
	return "fails: " + err.Error()
}

// raw is an event answer kept as its bytes.
type raw []byte

// MarshalVT returns the bytes.
func (r raw) MarshalVT() ([]byte, error) {
	return r, nil
}

// UnmarshalVT keeps a copy of data.
func (r *raw) UnmarshalVT(data []byte) error {
	*r = bytes.Clone(data)
	return nil
}
