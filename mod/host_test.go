package mod

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/paralin/modlock/src/wasm"
	playerspb "github.com/paralin/modlock/src/wasm/players"
)

// testHost answers a mod's calls in place of modlock-host.
type testHost struct {
	// methods answer the calls of their name. Any other call but Log fails.
	methods map[string]func(request []byte) (message, error)
	// logged are the lines the mod logged.
	logged []string
	// pawns are the pawns the Pawn method answers with, by slot.
	pawns map[int32]*Pawn
}

// useHost answers the test's calls, those for a player's pawn from pawns. It
// starts without a connection or a frame, as a mod does.
func useHost(t *testing.T) *testHost {
	// Restore the module's state after the test.
	t.Helper()
	heldExchange, heldConnections := exchange, connections
	t.Cleanup(func() { exchange, connections = heldExchange, heldConnections })
	connections = connectionSet{tenures: map[int32]uint32{}}
	resetClock(t)

	// Answer with a pawn for each slot the test gives one.
	h := &testHost{pawns: map[int32]*Pawn{}}
	h.methods = map[string]func([]byte) (message, error){
		"Pawn": func(request []byte) (message, error) {
			player := &playerspb.PlayerRequest{}
			if err := player.UnmarshalVT(request); err != nil {
				return nil, err
			}
			return &playerspb.PawnResponse{Pawn: h.pawns[player.GetPlayer()]}, nil
		},
		"Log": func(request []byte) (message, error) {
			line := &wasm.LogRequest{}
			err := line.UnmarshalVT(request)
			h.logged = append(h.logged, line.GetMessage())
			return nil, err
		},
	}
	exchange = h.exchange
	return h
}

// exchange answers one encoded call.
func (h *testHost) exchange(data []byte) ([]byte, error) {
	call := &wasm.Call{}
	if err := call.UnmarshalVT(data); err != nil {
		return nil, err
	}
	method, ok := h.methods[call.GetMethod()]
	if !ok {
		return (&wasm.Reply{Error: "no method " + call.GetMethod()}).MarshalVT()
	}
	return answer(method(call.GetRequest())).MarshalVT()
}

// report hands the library a player list, as the host does.
func report(players ...*Connection) {
	_ = registered.PlayersChanged(&PlayersChangedEvent{Players: players})
}

// TestCallsFailOutsideTheHost refuses every call of a mod that runs as a plain
// program, naming how to build it.
func TestCallsFailOutsideTheHost(t *testing.T) {
	if _, err := PlayerOf(0).Pawn(); err == nil || !strings.Contains(err.Error(), "GOOS=wasip1") {
		t.Fatalf("a call outside the host gave %v", err)
	}
}

// TestInvokeReportsFailures passes on why a call failed: the boundary, a reply
// that does not decode, and the host's own refusal.
func TestInvokeReportsFailures(t *testing.T) {
	// Fail at the boundary, then answer with bytes that are no reply.
	h := useHost(t)
	broken := errors.New("the boundary failed")
	exchange = func([]byte) ([]byte, error) { return nil, broken }
	if err := ServerCommand("status"); !errors.Is(err, broken) {
		t.Fatalf("a broken boundary gave %v", err)
	}
	exchange = func([]byte) ([]byte, error) { return []byte{0xff}, nil }
	if err := ServerCommand("status"); err == nil {
		t.Fatal("a reply that does not decode was accepted")
	}

	// Refuse the call, then accept it.
	exchange = h.exchange
	if err := ServerCommand("status"); err == nil || err.Error() != "no method ServerCommand" {
		t.Fatalf("a refused call gave %v", err)
	}
	var ran []string
	h.methods["ServerCommand"] = func(request []byte) (message, error) {
		command := &wasm.ServerCommandRequest{}
		err := command.UnmarshalVT(request)
		ran = append(ran, command.GetCommand())
		return nil, err
	}
	if err := ServerCommand("status"); err != nil || !slices.Equal(ran, []string{"status"}) {
		t.Fatalf("an accepted call ran %q, %v", ran, err)
	}
}

// TestFieldReadOfNoEntity checks that a handle that names no entity reads as
// nil, while another handle and the same number in another field stay.
func TestFieldReadOfNoEntity(t *testing.T) {
	for _, c := range []struct {
		kind        FieldType
		value, want any
	}{
		{FieldTypeHandle, float64(noEntity), nil},
		{FieldTypeHandle, float64(0), float64(0)},
		{FieldTypeHandle, float64(42), float64(42)},
		{FieldTypeUint32, float64(noEntity), float64(noEntity)},
		{FieldTypeHandle, nil, nil},
	} {
		if got := fieldRead(c.kind, c.value); got != c.want {
			t.Errorf("%v as %v reads as %v, want %v", c.value, c.kind, got, c.want)
		}
	}
}
