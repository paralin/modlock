package devtools

import (
	"context"
	"encoding/json"
	"maps"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	modcli "github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/session"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm/ui"
	"github.com/pkg/errors"
)

// failedState starts the state of a mod that failed, before why.
const failedState = "failed: "

// run is one dev server, from its start to its end.
type run struct {
	// project is the project it runs.
	project *project.Project
	// log is the file with the game server's console output.
	log string
	// started is the server, or nil until it started.
	started *Started
	// screens follows what the mod shows each player.
	screens *session.Screens
	// done closes when the server ended.
	done chan struct{}
	// err is why the server ended, set before done closes.
	err error

	// mu guards the fields below.
	mu sync.Mutex
	// ready is set once players can join.
	ready bool
	// mapName is the map they join.
	mapName string
	// mods holds each mod's state: running, or how it failed.
	mods map[string]string
	// newest is the mod that started or reloaded last.
	newest string
	// players holds each player's name by slot.
	players map[int32]string
	// calls receive the answer to each mod_eval in progress, by its ID.
	calls map[string]chan *control.ModCallResult
	// lastCall numbers the calls.
	lastCall uint64
	// changed closes when a field above changes.
	changed chan struct{}
}

// newRun returns a server for the built project that has not started.
func newRun(opened *project.Project) *run {
	return &run{
		project: opened,
		log:     filepath.Join(opened.Output(), "server.log"),
		screens: session.NewScreens(0),
		done:    make(chan struct{}),
		mods:    map[string]string{},
		players: map[int32]string{},
		calls:   map[string]chan *control.ModCallResult{},
		changed: make(chan struct{}),
	}
}

// watch keeps the server that started and, once it ends, calls cancel to
// release what it ran on.
func (r *run) watch(started *Started, cancel context.CancelFunc) {
	r.started = started
	go func() {
		r.err = started.Wait()
		cancel()
		close(r.done)
	}()
}

// follow keeps the state one event changes.
func (r *run) follow(event *control.HostEvent) {
	// The screens keep a state of their own.
	r.screens.Handle(event)

	// Change what the event is about.
	r.mu.Lock()
	defer r.mu.Unlock()
	switch body := event.GetBody().(type) {
	case *control.HostEvent_Ready:
		r.ready, r.mapName = true, body.Ready.GetMap()
	case *control.HostEvent_Started:
		r.mods[body.Started.GetMod()] = "running"
		r.newest = body.Started.GetMod()
	case *control.HostEvent_Failed:
		// The server's own failures name no mod.
		if body.Failed.GetMod() == "" {
			return
		}

		// A failed reload leaves the old build running, and the server does
		// not say so.
		r.mods[body.Failed.GetMod()] = failedState + body.Failed.GetError()
	case *control.HostEvent_Joined:
		r.players[body.Joined.GetSlot()] = body.Joined.GetName()
	case *control.HostEvent_Left:
		delete(r.players, body.Left.GetSlot())
	case *control.HostEvent_Called:
		if answer := r.calls[body.Called.GetId()]; answer != nil {
			answer <- body.Called
			delete(r.calls, body.Called.GetId())
		}
		return
	default:
		return
	}

	// Wake whoever waits for a change.
	close(r.changed)
	r.changed = make(chan struct{})
}

// ended reports whether the server ended.
func (r *run) ended() bool {
	select {
	case <-r.done:
		return true
	default:
		return false
	}
}

// settle waits until the mod in the project started or failed and players can
// join, the server ended, or ctx did.
func (r *run) settle(ctx context.Context) {
	for {
		r.mu.Lock()
		settled := r.ready && r.mods[r.project.Manifest.GetSlug()] != ""
		changed := r.changed
		r.mu.Unlock()
		if settled {
			return
		}
		select {
		case <-changed:
		case <-r.done:
			return
		case <-ctx.Done():
			return
		}
	}
}

// failed reports whether the mod in the project failed to start.
func (r *run) failed() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.HasPrefix(r.mods[r.project.Manifest.GetSlug()], failedState)
}

// newestMod returns the mod that started or reloaded last, or empty before
// the first.
func (r *run) newestMod() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.newest
}

// stop ends the server and waits until it has ended or ctx does.
func (r *run) stop(ctx context.Context) {
	r.started.Stop()
	select {
	case <-r.done:
	case <-ctx.Done():
	}
}

// reload asks the server to replace the running mod with the build at path.
// The returned context ends with ctx, after wait, or when the server ends.
func (r *run) reload(ctx context.Context, path string, wait time.Duration) (context.Context, context.CancelFunc, error) {
	// Ask for it.
	if err := r.started.Reload(ctx, path); err != nil {
		return nil, nil, err
	}

	// End the wait early when the server ends.
	limited, done := context.WithTimeout(ctx, wait)
	go func() {
		select {
		case <-r.done:
			done()
		case <-limited.Done():
		}
	}()
	return limited, done, nil
}

// input passes a player's input to the mods, and returns why none took it, or
// empty.
func (r *run) input(ctx context.Context, input *modcli.Input) string {
	return r.started.Input(ctx, input)
}

// call calls a service a mod serves and waits for its answer.
func (r *run) call(ctx context.Context, wait time.Duration, call *control.ModCall) (*control.ModCallResult, error) {
	// Expect the answer before asking.
	answer, end := r.expect(call)
	defer end()
	limited, done := context.WithTimeout(ctx, wait)
	defer done()
	if err := r.started.Call(limited, call); err != nil {
		return nil, err
	}

	// Wait for it.
	select {
	case result := <-answer:
		return result, nil
	case <-r.done:
		return nil, errors.New("the dev server stopped before the mod answered")
	case <-limited.Done():
		return nil, errors.Errorf("%s did not answer within %s", call.GetMod(), wait)
	}
}

// expect gives call an ID of its own and returns the channel that takes its
// answer, with the function that stops expecting one.
func (r *run) expect(call *control.ModCall) (<-chan *control.ModCallResult, func()) {
	// Number the call.
	answer := make(chan *control.ModCallResult, 1)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lastCall++
	call.Id = "eval-" + strconv.FormatUint(r.lastCall, 10)
	r.calls[call.Id] = answer

	// Forget it whether or not the answer came.
	return answer, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		delete(r.calls, call.GetId())
	}
}

// describe returns the server's state for a result.
func (r *run) describe() map[string]any {
	// Name the state it is in.
	r.mu.Lock()
	defer r.mu.Unlock()
	state := "starting"
	switch {
	case r.ended():
		state = "stopped"
	case r.ready:
		state = "running"
	}

	// Describe the mods and the players, with what else is known.
	described := map[string]any{
		"state":   state,
		"project": r.project.Dir,
		"mods":    maps.Clone(r.mods),
		"players": maps.Clone(r.players),
	}
	if r.ended() && r.err != nil {
		described["error"] = r.err.Error()
	}
	if r.mapName != "" {
		described["map"] = r.mapName
	}

	// Say where it is. The sandbox has no address and no console.
	if r.started.Sandbox != "" {
		described["sandbox"] = r.started.Sandbox
	} else {
		described["address"], described["server_log"] = r.started.Address, r.log
	}
	return described
}

// shown returns the nodes of each mod's interface on the first player's
// screen.
func (r *run) shown() (map[string][]map[string]any, error) {
	shown := map[string][]map[string]any{}
	screen, _ := r.screens.Screen()
	for _, tree := range screen.GetTrees() {
		for _, node := range tree.GetNodes() {
			described, err := describeNode(node)
			if err != nil {
				return nil, errors.Wrapf(err, "encode %s's node %s", tree.GetMod(), node.GetId())
			}
			shown[tree.GetMod()] = append(shown[tree.GetMod()], described)
		}
	}
	return shown, nil
}

// describeNode returns a node's fields without its styles, with its kind by
// name, such as button.
func describeNode(node *ui.Node) (map[string]any, error) {
	// Take the fields the node has as JSON.
	plain := node.CloneVT()
	plain.Style, plain.Hover = nil, nil
	data, err := plain.MarshalJSON()
	if err != nil {
		return nil, err
	}
	var fields map[string]any
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}

	// Shorten the kind's name.
	fields["kind"] = strings.ToLower(strings.TrimPrefix(node.GetKind().String(), "KIND_"))
	return fields, nil
}
