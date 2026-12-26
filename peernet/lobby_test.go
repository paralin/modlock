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
	application := &lobbyApplication{}
	for range 2 {
		err := service.holdLobbySocket(ctx, "signed-in", &publish.DevLobbyOpen{ModName: "Arena", Secret: 7, ManifestJson: []byte("local manifest")}, nil, results, application, func(state *publish.DevLobbyState) {
			if !state.GetSetup().EqualVT(reply) {
				t.Error("the opaque setup changed", state)
			}
			if application.offer(state.GetSetup()) {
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
	if !application.offer(refused) {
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
	if err := application.send(ctx, socket, failure); err == nil {
		t.Fatal("a closed socket accepted an adoption result")
	}
	if application.offer(reply) {
		t.Fatal("a failed Apply restarted the earlier game")
	}

	// Reconnect must replay the refusal, while the earlier game stays confirmed.
	err = service.holdLobbySocket(ctx, "signed-in", &publish.DevLobbyOpen{ModName: "Arena", Secret: 7, ManifestJson: []byte("local manifest")}, nil, results, application, func(state *publish.DevLobbyState) {
		if application.offer(state.GetSetup()) {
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

// TestSendKeepsTheSocketWhenTheSessionEnds sends a result as the session ends.
// The store still receives it, and the socket stays open for a normal close.
func TestSendKeepsTheSocketWhenTheSessionEnds(t *testing.T) {
	// The store reads one result, then waits for the socket to close.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	received := make(chan string, 1)
	closed := make(chan websocket.StatusCode, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Accept the host socket, read one result and wait for close.
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.CloseNow()
		if _, data, err := conn.Read(ctx); err == nil {
			result := &control.ServiceResult{}
			if err := result.UnmarshalVT(data); err != nil {
				t.Error(err)
			}
			received <- result.GetId()
			_, _, err = conn.Read(ctx)
			closed <- websocket.CloseStatus(err)
			return
		}
		closed <- -1
	}))
	defer server.Close()

	// Dial the test store socket.
	conn, _, err := websocket.Dial(ctx, server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()

	// Send with a session that has ended, then close.
	sessionCtx, end := context.WithCancel(ctx)
	end()
	setups := &lobbyApplication{}
	if err := setups.send(sessionCtx, conn, &control.ServiceResult{Id: "apply-1"}); err != nil {
		t.Fatal(err)
	}
	if err := conn.Close(websocket.StatusNormalClosure, ""); err != nil {
		t.Fatal(err)
	}
	if status := <-closed; status != websocket.StatusNormalClosure {
		t.Fatal("the store saw the socket close with", status)
	}
	if id := <-received; id != "apply-1" {
		t.Fatal("the store received", id)
	}
}

// TestOffer adopts configurations and only asks for a restart when a new one
// differs from the running one.
func TestOffer(t *testing.T) {
	// Adopt the first configuration.
	first, second := &control.ServiceReply{Id: "apply-1"}, &control.ServiceReply{Id: "apply-2"}
	setups := &lobbyApplication{}
	offer := func(next *control.ServiceReply, want bool) {
		t.Helper()
		if got := setups.offer(next); got != want {
			t.Errorf("offering %v restarts the mod: %v, want %v", next, got, want)
		}
	}
	offer(nil, false)
	offer(first, true)
	offer(first.CloneVT(), false)
	setups.adopt(&control.ServiceResult{Id: "apply-1"})

	// A failed one leaves the first running, and may be offered again after it.
	offer(second, true)
	setups.adopt(&control.ServiceResult{Id: "apply-2", Error: "no such map"})
	offer(first, false)
	offer(second, true)

	// An adopted one takes the first one's place.
	setups.adopt(&control.ServiceResult{Id: "apply-2"})
	offer(first, true)
	offer(nil, false)
}

// TestReplayNothing writes nothing before the first result.
func TestReplayNothing(t *testing.T) {
	if err := (&lobbyApplication{}).replay(t.Context(), nil); err != nil {
		t.Error(err)
	}
}

// newTestLobby returns a service and hostedLobby at origin with signIn, and
// the lobby states it reports.
func newTestLobby(t *testing.T, origin string, signIn fixedSignIn) (*Service, *hostedLobby, *[]*LobbyState) {
	// Generate a throwaway key and collect reported lobby states.
	t.Helper()
	key, _, err := crypto.GenerateEd25519Key(nil)
	if err != nil {
		t.Fatal(err)
	}
	service := NewService(origin, "", signIn)
	service.key, service.relay, service.admission = key, NewRelay("local"), NewAdmission(origin, key, signIn)

	// Collect reported lobby states for assertions.
	reports := &[]*LobbyState{}
	send := func(event *HostEvent) { *reports = append(*reports, event.GetLobby()) }
	lobby := &hostedLobby{
		req:     &LobbyRequest{ModName: "Arena"},
		secret:  7,
		rebuilt: make(chan struct{}, 1),
		results: make(chan *control.ServiceResult, 16),
		events:  send,
	}
	return service, lobby, reports
}

// TestLobbyRefused reports a refusal once without reconnecting and drops any
// relay the refused message carried.
func TestLobbyRefused(t *testing.T) {
	// Refuse every lobby.
	asked := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Accept the lobby open request and answer with a refusal and a relay.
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
	service, lobby, reports := newTestLobby(t, server.URL, fixedSignIn{Token: "good"})
	service.holdLobby(t.Context(), lobby)
	if len(*reports) != 1 || (*reports)[0].GetRefused() != "no such mod" || asked != 1 {
		t.Errorf("asked %d times and reported %v", asked, *reports)
	}
	if service.relay.current.Load() != nil {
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
		service, lobby, reports := newTestLobby(t, server.URL, fixedSignIn{Token: token})
		ctx, cancel := context.WithCancel(t.Context())
		record := lobby.events
		lobby.events = func(event *HostEvent) {
			record(event)
			cancel()
		}
		service.holdLobby(ctx, lobby)
		cancel()
		if len(*reports) != 1 {
			t.Fatalf("with sign-in %q reported %v", token, *reports)
		}
		if state := (*reports)[0]; state.GetSignedOut() != (token == "") || strings.Contains(state.GetRefused(), "modlock login") != (token != "") {
			t.Errorf("with sign-in %q reported %v", token, state)
		}
	}
}
