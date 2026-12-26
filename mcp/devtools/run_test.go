package devtools

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	modcli "github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/session"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm"
	"github.com/pkg/errors"
)

// silentServer is a server that takes calls and answers none.
type silentServer struct {
	// ended closes when the server ends.
	ended chan struct{}
	// refused is why it takes no call, or nil.
	refused error
}

// Reload answers with refused.
func (s *silentServer) Reload(context.Context, string) error { return s.refused }

// Call answers with refused.
func (s *silentServer) Call(context.Context, *control.ModCall) error { return s.refused }

// Input takes nothing.
func (s *silentServer) Input(context.Context, *modcli.Input) string { return "no mod took it" }

// Wait waits for the end, which is a crash.
func (s *silentServer) Wait() error {
	<-s.ended
	return errors.New("the server crashed")
}

// Stop does not end the server.
func (s *silentServer) Stop() {}

// newSilent returns a run of a silent server.
func newSilent() (*run, *silentServer) {
	// Build a run watching silentServer until its ended channel closes.
	server := &silentServer{ended: make(chan struct{})}
	r := &run{
		project: &project.Project{Dir: "duel", Manifest: &wasm.Manifest{Slug: "duel"}},
		screens: session.NewScreens(0),
		done:    make(chan struct{}),
		mods:    map[string]string{},
		players: map[int32]string{},
		calls:   map[string]chan *control.ModCallResult{},
		changed: make(chan struct{}),
		started: &Started{Server: server, Address: "127.0.0.1:27067"},
		cancel:  func() {},
	}
	go func() {
		r.err = server.Wait()
		close(r.done)
	}()
	return r, server
}

// TestCallEnds ends a call no mod answers after its wait, with its server, or
// at once when the server does not take it, and expects no answer after it.
func TestCallEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Nothing answers in time.
		r, server := newSilent()
		call := func() string {
			// Run a call expecting an error and no leftover call slot.
			t.Helper()
			result, err := r.call(t.Context(), time.Second, &control.ModCall{Mod: "duel"})
			if result != nil || err == nil || len(r.calls) != 0 {
				t.Fatalf("got %v, %v with %d calls left", result, err, len(r.calls))
			}
			return err.Error()
		}
		if got := call(); got != "duel did not answer within 1s" {
			t.Errorf("got %s", got)
		}

		// The server refuses, then crashes during a call.
		server.refused = errors.New("busy")
		if got := call(); got != "busy" {
			t.Errorf("got %s", got)
		}
		server.refused = nil
		time.AfterFunc(time.Millisecond, func() { close(server.ended) })
		if got := call(); !strings.Contains(got, "stopped before the mod answered") {
			t.Errorf("got %s", got)
		}
		if state := r.describe(); state["state"] != "stopped" || state["error"] != "the server crashed" || state["address"] != "127.0.0.1:27067" {
			t.Errorf("described as %v", state)
		}
	})
}

// TestReloadEnds ends the wait for a reload with the server, and does not
// start one the server refuses.
func TestReloadEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Refuse a reload when the server refuses it, then stop waiting when the server exits.
		r, server := newSilent()
		server.refused = errors.New("busy")
		if _, _, err := r.reload(t.Context(), "", time.Hour); err == nil {
			t.Error("a refused reload started")
		}

		// A reload ends its wait as soon as the server exits.
		server.refused = nil
		start := time.Now()
		waiting, done, err := r.reload(t.Context(), "", time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		defer done()
		time.AfterFunc(time.Second, func() { close(server.ended) })
		<-waiting.Done()
		if took := time.Since(start); took != time.Second {
			t.Errorf("waited %v", took)
		}
	})
}

// TestFollowState keeps the state of the mods and players, and settles once
// the project's mod started or failed and players can join.
func TestFollowState(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Wait for the mod while events arrive.
		r, server := newSilent()
		defer func() { close(server.ended) }()
		settled := make(chan struct{})
		go func() {
			defer close(settled)
			r.settle(t.Context())
		}()
		for _, event := range []*control.HostEvent{
			{Body: &control.HostEvent_Started{Started: &control.ModStarted{Mod: "other"}}},
			{Body: &control.HostEvent_Failed{Failed: &control.ModFailed{Error: "no mod's own"}}},
			{Body: &control.HostEvent_Failed{Failed: &control.ModFailed{Mod: "duel", Error: "no map"}}},
			{Body: &control.HostEvent_Joined{Joined: &control.PlayerJoined{Slot: 1, Name: "Ada"}}},
			{Body: &control.HostEvent_Joined{Joined: &control.PlayerJoined{Slot: 2, Name: "Bo"}}},
			{Body: &control.HostEvent_Left{Left: &control.PlayerLeft{Slot: 1}}},
			{Body: &control.HostEvent_Called{Called: &control.ModCallResult{Id: "eval-9"}}},
		} {
			r.follow(event)
		}

		// Settling waits for ServerReady after the mod fails.
		synctest.Wait()
		select {
		case <-settled:
			t.Error("settled before players could join")
		default:
		}
		r.follow(&control.HostEvent{Body: &control.HostEvent_Ready{Ready: &control.ServerReady{Map: "hl_arena"}}})
		<-settled

		// The state names what failed and who is left.
		state := r.describe()
		mods, _ := state["mods"].(map[string]string)
		players, _ := state["players"].(map[int32]string)
		r.mu.Lock()
		failed := strings.HasPrefix(r.mods[r.project.Manifest.GetSlug()], failedState)
		newest := r.newest
		r.mu.Unlock()
		if !failed || newest != "other" || state["state"] != "running" || state["map"] != "hl_arena" || len(mods) != 2 || mods["duel"] != "failed: no map" {
			t.Errorf("described as %v", state)
		}
		if len(players) != 1 || players[2] != "Bo" {
			t.Errorf("the players are %v", players)
		}
	})
}

// TestTurn hands the turn over in time, and closes without it when a call does
// not end.
func TestTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// A second call waits for the first, until its context ends.
		held := make(turn, 1)
		end, err := held.take(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if _, err := held.take(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("a second call got the turn, %v", err)
		}

		// Closing goes ahead after a while, and leaves the turn with its holder.
		start := time.Now()
		held.last()()
		if took := time.Since(start); took != closeWait || len(held) != 1 {
			t.Errorf("closed after %v with %d turns held", took, len(held))
		}
		end()
		held.last()()
		if len(held) != 0 {
			t.Error("closing kept the turn")
		}
	})
}

// TestDevServerAddress names what a client is missing to join: a server, one
// that still runs, or one with the game.
func TestDevServerAddress(t *testing.T) {
	// Check missing, running, sandbox-only and crashed server states.
	r, server := newSilent()
	held := &devServer{turn: make(turn, 1)}
	address := func() string {
		got, err := held.address()
		if err != nil {
			return err.Error()
		}
		return got
	}
	if got := address(); !strings.Contains(got, "no dev server is running") {
		t.Errorf("got %s", got)
	}
	held.run = r
	if got := address(); got != "127.0.0.1:27067" {
		t.Errorf("got %s", got)
	}
	r.started = &Started{Server: server, Sandbox: "no game"}
	if got := address(); !strings.Contains(got, "the sandbox has no server") || r.describe()["sandbox"] != "no game" {
		t.Errorf("got %s", got)
	}
	close(server.ended)
	<-r.done
	if got := address(); !strings.Contains(got, "the server crashed") {
		t.Errorf("got %s", got)
	}
}
