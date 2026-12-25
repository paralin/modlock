package peernet

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aperturerobotics/controllerbus/bus"
	"github.com/aperturerobotics/controllerbus/directive"
	"github.com/aperturerobotics/go-websocket"
	"github.com/aperturerobotics/starpc/srpc"
	"github.com/paralin/modlock/peernet/internal/guest"
	"github.com/paralin/modlock/publish"
	"github.com/paralin/modlock/session"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/s4wave/spacewave/net/link"
	"github.com/s4wave/spacewave/net/peer"
	"github.com/s4wave/spacewave/net/protocol"
	"github.com/s4wave/spacewave/net/stream"
	"github.com/sirupsen/logrus"
)

// linklessBus is a bus that holds no link, for streams that need none.
type linklessBus struct{ bus.Bus }

// AddDirective refuses to hold a link.
func (linklessBus) AddDirective(context.Context, directive.Directive, directive.ReferenceHandler) (directive.Instance, directive.Reference, error) {
	return nil, nil, errors.New("this bus holds no links")
}

// pipeStream is a session stream from guest over an in-memory pipe.
type pipeStream struct {
	link.MountedStream
	// guest is the peer that opened the stream.
	guest peer.ID
	// host is the host's end.
	host net.Conn
}

// GetStream returns the host's end.
func (p *pipeStream) GetStream() stream.Stream { return p.host }

// GetProtocolID names the session protocol.
func (p *pipeStream) GetProtocolID() protocol.ID { return SessionProtocolID }

// GetPeerID returns the guest.
func (p *pipeStream) GetPeerID() peer.ID { return p.guest }

// TestUnreadContentStaysBounded has one guest open content calls and read none
// of them. The host serves the guest's limit from one copy of the content,
// refuses the next, still serves another guest, and drops the copy once the
// calls end.
func TestUnreadContentStaysBounded(t *testing.T) {
	// Host a mod whose map is larger than one part.
	mod := t.TempDir()
	if err := os.MkdirAll(filepath.Join(mod, "maps"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mod, "maps", "hl_arena.vpk"), make([]byte, 2*contentPart), 0o644); err != nil {
		t.Fatal(err)
	}
	const code = 7
	server := &sessionServer{session: code, content: contentShare{mods: []string{mod}}, screens: session.NewScreens(0), chat: session.NewChat()}
	mux := srpc.NewMux()
	if err := SRPCRegisterSession(mux, server); err != nil {
		t.Fatal(err)
	}
	host := &hosting{ctx: t.Context(), bus: linklessBus{}, session: code, sessions: srpc.NewServer(mux)}
	open := func(id string) (net.Conn, error) {
		near, far := net.Pipe()
		t.Cleanup(func() { near.Close() })
		return near, host.HandleMountedStream(t.Context(), &pipeStream{guest: peer.ID(id), host: far})
	}
	content := func(conn net.Conn) (SRPCSession_ContentClient, error) {
		client := srpc.NewClient(func(_ context.Context, handle srpc.PacketDataHandler, closed srpc.CloseHandler) (srpc.PacketWriter, error) {
			packets := srpc.NewPacketReadWriter(conn)
			go packets.ReadPump(handle, closed)
			return packets, nil
		})
		return NewSRPCSessionClient(client).Content(t.Context(), &ContentRequest{Session: code})
	}
	readers := func() int {
		server.content.mu.Lock()
		defer server.content.mu.Unlock()
		if server.content.current == nil {
			return 0
		}
		return server.content.current.readers
	}
	await := func(want int) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); readers() != want; time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%d calls read the shared copy, want %d", readers(), want)
			}
		}
	}

	// Leave each call unread up to the limit, by sending the request bytes and
	// reading nothing back.
	request, err := (&ContentRequest{Session: code}).MarshalVT()
	if err != nil {
		t.Fatal(err)
	}
	var unread []net.Conn
	for range guest.MaxStreams {
		conn, err := open("loud")
		if err != nil {
			t.Fatal(err)
		}
		start := srpc.NewCallStartPacket(SRPCSessionServiceID, "Content", request, false)
		if err := srpc.NewPacketReadWriter(conn).WritePacket(start); err != nil {
			t.Fatal(err)
		}
		unread = append(unread, conn)
	}
	await(guest.MaxStreams)
	if _, err := open("loud"); err == nil {
		t.Fatal("the host served a stream past the guest's limit")
	}

	// Another guest reads the content whole.
	conn, err := open("quiet")
	if err != nil {
		t.Fatal(err)
	}
	parts, err := content(conn)
	if err != nil {
		t.Fatal(err)
	}
	size := 0
	for size < 2*contentPart {
		part, err := parts.Recv()
		if err != nil {
			t.Fatal(err)
		}
		size += len(part.GetData())
	}
	_ = parts.Close()

	// Ending the calls frees the copy and the guest's streams.
	for _, conn := range unread {
		_ = conn.Close()
	}
	await(0)
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		if _, err := open("loud"); err == nil {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the guest's ended streams still count")
		}
	}
}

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
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	mod := t.TempDir()
	build := func(manifest string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(mod, "mod.json"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	build("first build")
	host := func(ctx context.Context) SRPCPeerNet_HostClient {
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
