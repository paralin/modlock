package session

import (
	"encoding/binary"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/paralin/modlock/internal/localpeer"
	"github.com/paralin/modlock/src/host_app/control"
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

	// A mod supplies a generation in an otherwise valid UI update.
	event := &control.HostEvent{Body: &control.HostEvent_Ui{Ui: &control.UiChanged{
		Mod: "arena", Change: &ui.Change{Reset_: true, Generation: 1234},
	}}}
	conn := dialAs(t, link, event)
	received := <-events
	conn.Close()

	// The native event keeps its reset, while its metadata is host-owned.
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	change := received.GetUi().GetChange()
	if !change.GetReset_() || change.GetGeneration() != 0 {
		t.Fatalf("the mod selected the UI lifetime: %v", received)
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
