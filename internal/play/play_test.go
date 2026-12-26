package play

import (
	"bufio"
	"context"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/internal/report"
	"github.com/paralin/modlock/peernet"
	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/src/host_app/control"
)

// notes collects an operation's reports as a program's lines.
type notes struct {
	mu    sync.Mutex
	lines []string
}

// add takes one report.
func (n *notes) add(one report.Report) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if event := one.Event(); event != nil {
		data, _ := event.MarshalJSON()
		n.lines = append(n.lines, string(data))
	}
}

// text returns every line so far.
func (n *notes) text() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return strings.Join(n.lines, "\n")
}

// until fails the test unless what arrives within ten seconds.
func (n *notes) until(t *testing.T, what string) {
	t.Helper()
	for range 1000 {
		if strings.Contains(n.text(), what) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("no %q in\n%s", what, n.text())
}

// TestRunTakesInputUntilItCloses runs a mod in the sandbox for a program: a
// line over the old 64 KiB limit still reaches the mods, one over the new limit
// and one that is no input are named, and the run ends without an error when
// the program closes the input. The mod itself fails to load, which leaves the
// run going.
func TestRunTakesInputUntilItCloses(t *testing.T) {
	// Start the run.
	config(t)
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	built := makeBuilt(t, "demo", `"entry":"mod.wasm"`)
	write(t, filepath.Join(built, "mod.wasm"), "not a module")
	reader, writer := io.Pipe()
	var said notes
	ended := make(chan error, 1)
	go func() {
		ended <- Run(t.Context(), Options{Mods: []string{built}, Sandbox: true, Input: reader, Program: true}, said.add)
	}()
	said.until(t, `"failed"`)

	// Send the lines.
	long := strings.Repeat("a", 70<<10)
	for _, line := range []string{`{"command":"` + long + `"}`, strings.Repeat("b", maxLine+1), "nonsense"} {
		if _, err := io.WriteString(writer, line+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	said.until(t, "no mod handled "+long)
	said.until(t, "the input line is longer than 10 MB")
	said.until(t, "the input is not a cli.Input")

	// Close the input.
	_ = writer.Close()
	select {
	case err := <-ended:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the run went on after its input closed")
	}
}

// TestRunEndsWithItsContext ends a run whose input stays open.
func TestRunEndsWithItsContext(t *testing.T) {
	config(t)
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	built := makeBuilt(t, "demo", `"entry":"mod.wasm"`)
	write(t, filepath.Join(built, "mod.wasm"), "not a module")
	ctx, cancel := context.WithCancel(t.Context())
	reader, _ := io.Pipe()
	var said notes
	ended := make(chan error, 1)
	go func() {
		ended <- Run(ctx, Options{Mods: []string{built}, Sandbox: true, Lobby: true, Input: reader}, said.add)
	}()
	said.until(t, "guests join only a game server, not the sandbox")
	cancel()
	if err := <-ended; err != nil {
		t.Fatal(err)
	}
}

// TestApplyRestartsFailedMod reloads an unchanged build when the running mod
// failed, while skipping reloads when the running mod did not fail.
func TestApplyRestartsFailedMod(t *testing.T) {
	var reloads int
	fake := game(&fakeGame{reload: func(context.Context, string) error {
		reloads++
		return nil
	}})
	r := &run{
		Options: Options{Project: &project.Project{Dir: t.TempDir()}, Watch: true},
		send:    func(report.Report) {},
	}
	r.playing.Store(&fake)
	sum := [32]byte{1, 2, 3}
	loaded := sum

	// Unchanged build with healthy mod skips reload.
	if err := r.apply(t.Context(), built{sum: sum}, &loaded); err != nil {
		t.Fatal(err)
	}
	if reloads != 0 {
		t.Fatalf("healthy unchanged build reloaded %d times, want 0", reloads)
	}

	// Failed event forces reload even on identical build fingerprint.
	r.modFailed.Store(true)
	if err := r.apply(t.Context(), built{sum: sum}, &loaded); err != nil {
		t.Fatal(err)
	}
	if reloads != 1 {
		t.Fatalf("failed mod unchanged build reloaded %d times, want 1", reloads)
	}
}

type fakeGame struct {
	reload func(context.Context, string) error
}

func (f *fakeGame) Reload(ctx context.Context, path string) error { return f.reload(ctx, path) }
func (f *fakeGame) Call(context.Context, *control.ModCall) error  { return nil }
func (f *fakeGame) Deliver(context.Context, *cli.Input) error     { return nil }
func (f *fakeGame) Share(context.Context, *sharing)               {}
func (f *fakeGame) Wait() error                                   { return nil }
func (f *fakeGame) Stop()                                         {}

// TestReadLine reads lines of each length and end.
func TestReadLine(t *testing.T) {
	limit := strings.Repeat("x", maxLine-1)
	reader := bufio.NewReader(strings.NewReader("one\r\n\n" + limit + "\n" + limit + "xx\nlast"))
	for i, want := range []struct {
		line string
		long bool
		err  error
	}{{line: "one"}, {}, {line: limit}, {long: true}, {line: "last", err: io.EOF}} {
		line, long, err := readLine(reader)
		if line != want.line || long != want.long || err != want.err {
			t.Errorf("line %d: %d bytes, long %v, %v; want %d, %v, %v", i, len(line), long, err, len(want.line), want.long, want.err)
		}
	}
}

// TestCommandLine checks a game session sends the console command the
// player's game would: a press as the game's button sends it, a layout's
// press with its payload in base64url as actionCommand writes it, and a
// typed command without its optional slash.
func TestCommandLine(t *testing.T) {
	command := func(line string) *cli.Input {
		return &cli.Input{Body: &cli.Input_Command{Command: line}}
	}
	press := func(action, payload string) *cli.Input {
		return &cli.Input{Body: &cli.Input_Press{Press: &cli.Press{
			Mod: "arena", Node: "card", Action: action, Payload: payload,
		}}}
	}
	cases := []struct {
		in   *cli.Input
		want string
	}{
		{command("roll"), "roll"},
		{command("  /start  "), "start"},
		{command(""), ""},
		{press("", ""), "modlockpress arena card"},
		{press("close", ""), "modlockaction arena card close"},
		{press("vote", `{"vote":1}`), "modlockaction arena card vote eyJ2b3RlIjoxfQ"},
		{press("name", "Anaïs"), "modlockaction arena card name QW5hw69z"},
		{&cli.Input{Body: &cli.Input_Change{Change: &cli.Change{Mod: "arena"}}}, ""},
	}
	for _, c := range cases {
		if got := commandLine(c.in); got != c.want {
			t.Errorf("commandLine(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestHosting checks what each change to a hosted session tells a person and a
// program, from each state that matters.
func TestHosting(t *testing.T) {
	// Name the events.
	const url = "https://service.test/lobby?lobby=1"
	code := &peernet.HostEvent{Body: &peernet.HostEvent_JoinCode{JoinCode: "secret"}}
	paused := &peernet.HostEvent{Body: &peernet.HostEvent_Paused{Paused: "you are signed out"}}
	resumed := &peernet.HostEvent{Body: &peernet.HostEvent_Paused{}}
	lobby := func(state *peernet.LobbyState) *peernet.HostEvent {
		return &peernet.HostEvent{Body: &peernet.HostEvent_Lobby{Lobby: state}}
	}
	opened := lobby(&peernet.LobbyState{State: &peernet.LobbyState_Url{Url: url}})
	moved := lobby(&peernet.LobbyState{State: &peernet.LobbyState_Url{Url: url + "2"}})
	reconnecting := lobby(&peernet.LobbyState{State: &peernet.LobbyState_Reconnecting{}})
	refused := lobby(&peernet.LobbyState{State: &peernet.LobbyState_Refused{Refused: "lobby refused"}})
	signedOut := lobby(&peernet.LobbyState{State: &peernet.LobbyState_SignedOut{SignedOut: true}})

	// Say each state's lines for the last event of a run of them.
	link := []string{"hosting at " + url, "friends join from this page in the Hyperline desktop, or run: modlock join " + url}
	for _, c := range []struct {
		name    string
		byCode  bool
		events  []*peernet.HostEvent
		person  []string
		program string
	}{
		{"a code asked for", true, []*peernet.HostEvent{code}, []string{"hosting; on the other PC run: modlock join secret"}, `{"joinCode":"secret"}`},
		{"a code kept back", false, []*peernet.HostEvent{code}, nil, `{"joinCode":"secret"}`},
		{"paused", true, []*peernet.HostEvent{code, paused}, []string{"hosting paused: you are signed out"}, `{"joinCode":"secret","paused":"you are signed out"}`},
		{"resumed", true, []*peernet.HostEvent{code, paused, resumed}, []string{"hosting resumed"}, `{"joinCode":"secret"}`},
		{"a lobby before the code", false, []*peernet.HostEvent{opened}, link, ""},
		{"a lobby", false, []*peernet.HostEvent{code, opened}, link, `{"joinCode":"secret","lobbyUrl":"` + url + `"}`},
		{"reconnecting", false, []*peernet.HostEvent{code, opened, reconnecting}, []string{"lobby: reconnecting"}, `{"joinCode":"secret","reconnecting":true}`},
		{"still reconnecting", false, []*peernet.HostEvent{code, opened, reconnecting, reconnecting}, nil, `{"joinCode":"secret","reconnecting":true}`},
		{"back", false, []*peernet.HostEvent{code, opened, reconnecting, opened}, []string{"lobby: back"}, `{"joinCode":"secret","lobbyUrl":"` + url + `"}`},
		{"moved", false, []*peernet.HostEvent{code, opened, moved}, []string{"lobby closed: the connection to hyperline.gg was lost", link[0] + "2", link[1] + "2"}, `{"joinCode":"secret","lobbyUrl":"` + url + `2"}`},
		{"refused", false, []*peernet.HostEvent{code, refused}, []string{"lobby refused", "to let friends join by code meanwhile, play with --host as well; they can join by code only over a direct connection"}, `{"joinCode":"secret","unlisted":"lobby refused"}`},
		{"refused beside a code", true, []*peernet.HostEvent{code, refused}, []string{"lobby refused"}, `{"joinCode":"secret","unlisted":"lobby refused"}`},
		{"signed out", false, []*peernet.HostEvent{code, paused, signedOut}, nil, `{"joinCode":"secret","unlisted":"sign in with modlock login to list it on hyperline.gg","paused":"you are signed out"}`},
	} {
		// Run the events, keeping the last one's reports.
		state := hosting{byCode: c.byCode}
		var reports []report.Report
		for _, event := range c.events {
			state, reports = state.next(event)
		}
		var person []string
		program := ""
		for _, one := range reports {
			if line := one.Line(); line != nil {
				person = append(person, line.Text)
			}
			if event := one.Event(); event != nil {
				data, _ := event.GetHosting().MarshalJSON()
				program = string(data)
			}
		}
		if strings.Join(person, "\n") != strings.Join(c.person, "\n") {
			t.Errorf("%s: told %q, want %q", c.name, person, c.person)
		}
		if program != c.program {
			t.Errorf("%s: reported %s, want %s", c.name, program, c.program)
		}
	}
}

// TestJoinSteps gives each step a joiner can reach its own line, so a step
// added to the daemon is not shown as the generic one.
func TestJoinSteps(t *testing.T) {
	seen := map[string]bool{}
	for value := range peernet.JoinStep_name {
		line := joinStep(peernet.JoinStep(value))
		if seen[line] {
			t.Errorf("%v shows %q, which another step shows too", peernet.JoinStep(value), line)
		}
		seen[line] = true
	}
}
