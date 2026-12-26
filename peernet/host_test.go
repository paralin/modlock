package peernet

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aperturerobotics/go-websocket"
	"github.com/aperturerobotics/starpc/srpc"
	"github.com/paralin/modlock/publish"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/sirupsen/logrus"
)

// TestHostHoldsItsLobby hosts a session with a dev lobby at a local service. The
// call sends its join code first, then the lobby's page and the setup the store
// offers; it passes the setup's result back, opens the lobby again with the
// manifest of a rebuilt mod, refuses a second session meanwhile, and closes the
// lobby's socket normally before it returns.
func TestHostHoldsItsLobby(t *testing.T) {
	// The service admits the peer and holds each lobby socket until it closes.
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	setup := &control.ServiceReply{Mod: "arena", Service: "lobby", Method: "setup", Id: "apply-1"}
	opened := make(chan *publish.DevLobbyOpen, 4)
	applied := make(chan *control.ServiceResult, 4)
	closed := make(chan websocket.StatusCode, 4)
	broken := func(what string, err error) {
		// The test ends while its last session still opens a lobby.
		if ctx.Err() == nil {
			t.Error(what, err)
		}
	}

	// Serve admission and dev lobby sockets over a local HTTP server.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Accept admission and lobby sockets and reject other paths.
		if r.URL.Path != AdmitPath && r.URL.Path != DevLobbyPath {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		if r.URL.Path == AdmitPath {
			<-conn.CloseRead(ctx).Done()
			return
		}

		// Record the lobby open request and send back its URL and setup.
		_, data, err := conn.Read(ctx)
		open := &publish.DevLobbyOpen{}
		if err != nil || open.UnmarshalVT(data) != nil {
			broken("the lobby sent no request", err)
			return
		}
		opened <- open
		data, err = (&publish.DevLobbyState{State: &publish.DevLobbyState_Url{Url: "/play?lobby=local"}, Setup: setup}).MarshalVT()
		if err != nil || conn.Write(ctx, websocket.MessageBinary, data) != nil {
			broken("the lobby took no answer", err)
			return
		}

		// Read setup results until the host closes the socket.
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				closed <- websocket.CloseStatus(err)
				return
			}
			result := &control.ServiceResult{}
			if err := result.UnmarshalVT(data); err != nil {
				t.Error(err)
			}
			applied <- result
		}
	}))
	defer server.Close()
	defer cancel()

	// Run the peer and call it as a program on the PC does.
	log := logrus.New()
	log.SetOutput(io.Discard)
	service := NewService(server.URL, filepath.Join(t.TempDir(), "peer.pem"), fixedSignIn{Token: "good", Account: "creator"})
	go func() { _ = service.Run(ctx, logrus.NewEntry(log)) }()
	mux := srpc.NewMux()
	if err := service.Register(mux); err != nil {
		t.Fatal(err)
	}
	client := NewSRPCPeerNetClient(srpc.NewClient(srpc.NewServerPipe(srpc.NewServer(mux))))

	// Prepare a mod directory and helpers to open a host stream and report events.
	mod := t.TempDir()
	build := func(manifest string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(mod, "mod.json"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	build("first build")
	host := func(ctx context.Context) SRPCPeerNet_HostClient {
		// Start a host stream with the local mod and a dev lobby request.
		t.Helper()
		call, err := client.Host(ctx)
		if err == nil {
			err = call.Send(&HostInput{Body: &HostInput_Start{Start: &HostRequest{Port: 27015, Mods: []string{mod}, Lobby: &LobbyRequest{ModName: "Arena", Version: "1"}}}})
		}
		if err != nil {
			t.Fatal(err)
		}
		return call
	}
	hosting, stop := context.WithCancel(ctx)
	defer stop()
	call := host(hosting)
	report := func(event *control.HostEvent) {
		t.Helper()
		if err := call.Send(&HostInput{Body: &HostInput_Server{Server: event}}); err != nil {
			t.Fatal(err)
		}
	}

	// The join code comes first and names the peer and the lobby's session.
	event, err := call.Recv()
	if err != nil {
		t.Fatal(err)
	}
	code, err := ParseJoinCode(event.GetJoinCode())
	if err != nil {
		t.Fatal(event, err)
	}
	local, err := client.GetPeer(ctx, &GetPeerRequest{})
	if err != nil || local.GetPeerId() != code.Host.String() {
		t.Fatalf("the code names %v, not %v: %v", code.Host, local, err)
	}

	// Verify the lobby opens with the first manifest and delivers setup and URL.
	open := <-opened
	if open.GetSecret() != code.Session || open.GetModName() != "Arena" || open.GetVersion() != "1" || string(open.GetManifestJson()) != "first build" {
		t.Fatal("the lobby asked for", open)
	}
	for offered, url := false, ""; !offered || url == ""; {
		event, err := call.Recv()
		if err != nil {
			t.Fatal(err)
		}
		offered = offered || event.GetSetup().EqualVT(setup)
		url += event.GetLobby().GetUrl()
	}

	// A second session is refused while this one runs.
	if event, err := host(ctx).Recv(); err == nil {
		t.Fatal("a second session started with", event)
	}

	// The setup's result reaches the store, and again on the socket a rebuilt
	// mod opens.
	report(&control.HostEvent{Body: &control.HostEvent_ServiceApplied{ServiceApplied: &control.ServiceResult{Id: setup.GetId()}}})
	if result := <-applied; result.GetId() != setup.GetId() {
		t.Fatal("the store received", result)
	}
	build("second build")
	report(&control.HostEvent{Body: &control.HostEvent_Started{Started: &control.ModStarted{Reloaded: true}}})
	if open := <-opened; open.GetSecret() != code.Session || string(open.GetManifestJson()) != "second build" {
		t.Fatal("the rebuilt mod asked for", open)
	}
	if result := <-applied; result.GetId() != setup.GetId() {
		t.Fatal("the store received again", result)
	}
	<-closed

	// Ending the call closes the lobby, and another session can start.
	stop()
	if status := <-closed; status != websocket.StatusNormalClosure {
		t.Fatal("the lobby's socket closed with", status)
	}
	for ctx.Err() == nil {
		if event, err := host(ctx).Recv(); err == nil {
			if event.GetJoinCode() == "" || event.GetJoinCode() == code.String() {
				t.Fatal("the next session started with", event)
			}
			return
		}
	}
	t.Fatal("no session could start after the first ended")
}
