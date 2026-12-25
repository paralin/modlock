package peernet

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aperturerobotics/go-websocket"
	"github.com/paralin/modlock/publish"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/s4wave/spacewave/net/crypto"
)

// TestLobbySetupReconnect exchanges a real lobby socket's configuration and
// acknowledgement, then repeats the acknowledgement after a dropped socket.
func TestLobbySetupReconnect(t *testing.T) {
	// The store supplies an opaque setup and checks what survives the network.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	reply := &control.ServiceReply{Mod: "arena", Service: "lobby", Method: "setup", Id: "apply-1", Payload: []byte("two players per team")}
	received := make(chan *control.ServiceResult, 2)
	failures := make(chan error, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			failures <- err
			return
		}
		defer conn.CloseNow()
		_, data, err := conn.Read(ctx)
		if err != nil {
			failures <- err
			return
		}
		open := &publish.DevLobbyOpen{}
		if err := open.UnmarshalVT(data); err != nil {
			failures <- err
			return
		}
		if string(open.GetManifestJson()) != "local manifest" {
			t.Error("the local manifest was lost")
		}
		data, err = (&publish.DevLobbyState{State: &publish.DevLobbyState_Url{Url: "/play?lobby=local"}, Setup: reply}).MarshalVT()
		if err == nil {
			err = conn.Write(ctx, websocket.MessageBinary, data)
		}
		if err != nil {
			failures <- err
			return
		}
		_, data, err = conn.Read(ctx)
		if err != nil {
			failures <- err
			return
		}
		result := &control.ServiceResult{}
		if err := result.UnmarshalVT(data); err != nil {
			failures <- err
			return
		}
		received <- result
	}))
	defer server.Close()

	// The first connection reports adoption to the store. Reconnecting repeats
	// that result without needing another reload of the running mod.
	key, _, err := crypto.GenerateEd25519Key(nil)
	if err != nil {
		t.Fatal(err)
	}
	service := &Service{origin: server.URL, key: key}
	results := make(chan *control.ServiceResult, 1)
	held := &lobby{service: service, open: &publish.DevLobbyOpen{ModName: "Arena", Secret: 7, ManifestJson: []byte("local manifest")}, applied: results}
	for range 2 {
		err := held.holdSocket(ctx, "signed-in", func(state *publish.DevLobbyState) {
			if !state.GetSetup().EqualVT(reply) {
				t.Error("the opaque setup changed", state)
			}
			if held.setups.Offer(state.GetSetup()) {
				results <- &control.ServiceResult{Id: reply.GetId()}
			}
		})
		if err == nil {
			t.Fatal("the dropped socket remained open")
		}
		select {
		case result := <-received:
			if result.GetId() != reply.GetId() || result.GetError() != "" {
				t.Fatal("lost adoption result", result)
			}
		case err := <-failures:
			t.Fatal(err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}

	// A refused newer setup must not restart the previous successful game.
	refused := reply.CloneVT()
	refused.Id = "apply-2"
	if !held.setups.Offer(refused) {
		t.Fatal("a new setup was skipped")
	}

	// A deterministic closed socket refuses the write after recording the result.
	closed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err == nil {
			conn.CloseNow()
		}
	}))
	defer closed.Close()
	socket, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(closed.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	socket.CloseNow()
	failure := &control.ServiceResult{Id: refused.GetId(), Error: "reload failed"}
	if err := held.setups.Send(ctx, socket, failure); err == nil {
		t.Fatal("a closed socket accepted an adoption result")
	}
	if held.setups.Offer(reply) {
		t.Fatal("a failed Apply restarted the earlier game")
	}

	// Reconnect must replay the refusal, while the earlier game stays confirmed.
	err = held.holdSocket(ctx, "signed-in", func(state *publish.DevLobbyState) {
		if held.setups.Offer(state.GetSetup()) {
			t.Error("reconnecting restarted the confirmed configuration")
		}
	})
	if err == nil {
		t.Fatal("the dropped socket remained open after refusal replay")
	}
	select {
	case result := <-received:
		if !result.EqualVT(failure) {
			t.Fatalf("refusal replay = %v, want %v", result, failure)
		}
	case err := <-failures:
		t.Fatal(err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

// TestLobbyRefused reports why the service opened no lobby and stops asking,
// and leaves the peer's links no relay.
func TestLobbyRefused(t *testing.T) {
	// Refuse every lobby.
	asked := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.CloseNow()
		if _, _, err := conn.Read(r.Context()); err != nil {
			t.Error(err)
		}
		refused := &publish.DevLobbyState{State: &publish.DevLobbyState_Refused{Refused: &publish.Error{Message: "no such mod"}}, Relay: &publish.Relay{}}
		data, err := refused.MarshalVT()
		if err == nil {
			err = conn.Write(r.Context(), websocket.MessageBinary, data)
		}
		if err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()

	// Hold a lobby until it gives up.
	held, reports := newTestLobby(t, server.URL, fixedSignIn{Token: "good"})
	held.hold(t.Context())
	if len(*reports) != 1 || (*reports)[0].GetRefused() != "no such mod" || asked != 1 {
		t.Errorf("asked %d times and reported %v", asked, *reports)
	}
	if held.service.relay.current.Load() != nil {
		t.Error("the closed lobby left its relay")
	}
}

// TestLobbyNeedsASignIn reports a missing sign-in and a refused one, and waits
// for another without asking again.
func TestLobbyNeedsASignIn(t *testing.T) {
	// Refuse every sign-in.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	for _, token := range []string{"", "stale"} {
		// End the wait at the first report.
		held, reports := newTestLobby(t, server.URL, fixedSignIn{Token: token})
		ctx, cancel := context.WithCancel(t.Context())
		record := held.send
		held.send = func(event *HostEvent) {
			record(event)
			cancel()
		}
		held.hold(ctx)
		cancel()
		if len(*reports) != 1 {
			t.Fatalf("with sign-in %q reported %v", token, *reports)
		}
		if state := (*reports)[0]; state.GetSignedOut() != (token == "") || strings.Contains(state.GetRefused(), "modlock login") != (token != "") {
			t.Errorf("with sign-in %q reported %v", token, state)
		}
	}
}

// newTestLobby returns a lobby at origin for a service with the sign-in, and
// the states it reports.
func newTestLobby(t *testing.T, origin string, signIn fixedSignIn) (*lobby, *[]*LobbyState) {
	t.Helper()
	key, _, err := crypto.GenerateEd25519Key(nil)
	if err != nil {
		t.Fatal(err)
	}
	service := NewService(origin, "", signIn)
	service.key, service.relay, service.admission = key, NewRelay("local"), NewAdmission(origin, key, signIn)
	reports := &[]*LobbyState{}
	send := func(event *HostEvent) { *reports = append(*reports, event.GetLobby()) }
	return newLobby(service, &LobbyRequest{ModName: "Arena"}, newHostedServer(7, nil, send), send), reports
}
