package session

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/paralin/modlock/session/internal/localpeer"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm/controllers"
	"github.com/paralin/modlock/src/wasm/players"
	"github.com/paralin/modlock/src/wasm/ui"
)

// TestControlOwnsUiGeneration keeps mod-authored lifetime metadata out of
// native events before they reach any screen owner or peer feed.
func TestControlOwnsUiGeneration(t *testing.T) {
	// Start the real native control boundary and record the event it forwards.
	link, err := NewControl()
	if err != nil {
		t.Fatal(err)
	}
	defer link.Close()
	events, done := make(chan *control.HostEvent, 1), make(chan error, 1)
	go func() {
		done <- link.Run(t.Context(), func(event *control.HostEvent) { events <- event })
	}()

	// A mod supplies a generation and a run in an otherwise valid UI update.
	event := &control.HostEvent{Body: &control.HostEvent_Ui{Ui: &control.UiChanged{
		Mod: "arena", Change: &ui.Change{Reset_: true, Generation: 1234, Run: 1234},
	}}}
	conn := dialAs(t, link, event)
	received := <-events
	conn.Close()

	// The native event keeps its reset, while its metadata is host-owned.
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	change := received.GetUi().GetChange()
	if !change.GetReset_() || change.GetGeneration() != 0 || change.GetRun() != 0 {
		t.Fatalf("the mod selected the UI lifetime or run: %v", received)
	}
}

// dialAs connects to link as a host does and sends its first event.
func dialAs(t *testing.T, link *Control, event *control.HostEvent) net.Conn {
	// Connect.
	t.Helper()
	conn, err := net.Dial("tcp", link.Address())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	// Send the event in its frame.
	data, err := event.MarshalVT()
	if err != nil {
		t.Fatal(err)
	}
	frame := binary.LittleEndian.AppendUint32(nil, uint32(len(data)))
	if _, err := conn.Write(append(frame, data...)); err != nil {
		t.Fatal(err)
	}
	return conn
}

// TestControlServesItsOwnUser has another user's program connect first and
// send an event. The link reports the refusal, takes nothing from that program
// and sends it nothing, and serves the host that connects next. The system's
// own answer passes the host; the test names the other program's connection as
// another user's, since it runs as one user.
func TestControlServesItsOwnUser(t *testing.T) {
	// Queue a request, which waits for the host.
	link, err := NewControl()
	if err != nil {
		t.Fatal(err)
	}
	defer link.Close()
	if err := link.SetRoles(t.Context(), &players.RolesTable{Mod: "arena"}); err != nil {
		t.Fatal(err)
	}

	// Connect the other user's program, then the host.
	started := func(mod string) *control.HostEvent {
		return &control.HostEvent{Body: &control.HostEvent_Started{Started: &control.ModStarted{Mod: mod}}}
	}
	other := dialAs(t, link, started("forged"))
	host := dialAs(t, link, started("arena"))
	link.check = func(conn net.Conn) error {
		if conn.RemoteAddr().String() == other.LocalAddr().String() {
			return localpeer.ErrOtherUser
		}
		return localpeer.CheckUser(conn)
	}

	// The refusal is reported, and the host's event is the first to arrive.
	events := make(chan *control.HostEvent, 2)
	go func() { _ = link.Run(t.Context(), func(event *control.HostEvent) { events <- event }) }()
	if failure := (<-events).GetFailed().GetError(); !strings.Contains(failure, localpeer.ErrOtherUser.Error()) {
		t.Fatalf("the refusal was reported as %q", failure)
	}
	if mod := (<-events).GetStarted().GetMod(); mod != "arena" {
		t.Fatalf("the first event is from %q", mod)
	}

	// The host receives the request, and the other program nothing.
	for _, conn := range []net.Conn{host, other} {
		if err := conn.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	var header [frameHeader]byte
	if _, err := io.ReadFull(host, header[:]); err != nil {
		t.Fatal("the host received no request:", err)
	}
	if n, _ := other.Read(header[:]); n != 0 {
		t.Fatal("the other user's program received a request")
	}
}

// TestControlSendsRequests sends the host each request made before it dialed
// and after, in order, until its context ends.
func TestControlSendsRequests(t *testing.T) {
	// Queue a request, then dial as the host.
	link, err := NewControl()
	if err != nil {
		t.Fatal(err)
	}
	defer link.Close()
	if err := link.Command(t.Context(), "hello"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- link.Run(ctx, func(*control.HostEvent) {}) }()
	conn, err := net.Dial("tcp", link.Address())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	// Make the rest while it is connected.
	for _, err := range []error{
		link.Reload(ctx, "mod"),
		link.Call(ctx, &control.ModCall{Mod: "arena"}),
		link.SetService(ctx, &control.ServiceReply{Mod: "arena"}),
		link.Controllers(ctx, &controllers.ControllerFrames{}),
		link.Release(ctx),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	for i, arrived := range []func(*control.ControlRequest) bool{
		func(r *control.ControlRequest) bool { return r.GetCommand() == "hello" },
		func(r *control.ControlRequest) bool { return r.GetReload().GetPath() == "mod" },
		func(r *control.ControlRequest) bool { return r.GetCall().GetMod() == "arena" },
		func(r *control.ControlRequest) bool { return r.GetService().GetMod() == "arena" },
		func(r *control.ControlRequest) bool {
			_, ok := r.GetBody().(*control.ControlRequest_Controllers)
			return ok
		},
		func(r *control.ControlRequest) bool {
			_, ok := r.GetBody().(*control.ControlRequest_Release)
			return ok
		},
	} {
		if request := readRequest(t, conn); !arrived(request) {
			t.Fatalf("request %d arrived as %v", i, request)
		}
	}

	// End the link.
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("the link ended with %v", err)
	}
}

// TestControlGivesUpOnARequest fills the queue of a link no host dialed. The
// next request waits for room only as long as its context.
func TestControlGivesUpOnARequest(t *testing.T) {
	link, err := NewControl()
	if err != nil {
		t.Fatal(err)
	}
	defer link.Close()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var full error
	for full == nil {
		full = link.Command(ctx, "late")
	}
	if !errors.Is(full, context.Canceled) {
		t.Fatalf("a request after the end failed with %v", full)
	}
}

// readRequest reads one framed request as the host does.
func readRequest(t *testing.T, conn net.Conn) *control.ControlRequest {
	t.Helper()
	var header [frameHeader]byte
	if _, err := io.ReadFull(conn, header[:]); err != nil {
		t.Fatal(err)
	}
	data := make([]byte, binary.LittleEndian.Uint32(header[:]))
	if _, err := io.ReadFull(conn, data); err != nil {
		t.Fatal(err)
	}
	request := &control.ControlRequest{}
	if err := request.UnmarshalVT(data); err != nil {
		t.Fatal(err)
	}
	return request
}
