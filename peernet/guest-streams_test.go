package peernet

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aperturerobotics/controllerbus/bus"
	"github.com/aperturerobotics/controllerbus/directive"
	"github.com/aperturerobotics/starpc/srpc"
	"github.com/paralin/modlock/session"
	"github.com/s4wave/spacewave/net/link"
	"github.com/s4wave/spacewave/net/peer"
	"github.com/s4wave/spacewave/net/protocol"
	"github.com/s4wave/spacewave/net/stream"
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
	open := func(guest string) (net.Conn, error) {
		near, far := net.Pipe()
		t.Cleanup(func() { near.Close() })
		return near, host.HandleMountedStream(t.Context(), &pipeStream{guest: peer.ID(guest), host: far})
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
	for range maxGuestStreams {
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
	await(maxGuestStreams)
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

// TestProgressStreamEndsAStalledWrite closes a stream whose peer reads nothing
// for the quiet time, and keeps one whose peer reads slowly for longer.
func TestProgressStreamEndsAStalledWrite(t *testing.T) {
	// A peer who takes a part now and then receives everything.
	near, far := net.Pipe()
	defer near.Close()
	data := make([]byte, 4*progressPart)
	const quiet = 200 * time.Millisecond
	go func() {
		buffer := make([]byte, progressPart)
		for read := 0; read < len(data); {
			time.Sleep(quiet / 4)
			n, err := near.Read(buffer)
			if err != nil {
				return
			}
			read += n
		}
	}()
	strm := &progressStream{Stream: far, quiet: quiet}
	if n, err := strm.Write(data); err != nil || n != len(data) {
		t.Fatalf("a slow peer got %d bytes, %v", n, err)
	}

	// Once the peer stops, the write fails and the stream is closed.
	if _, err := strm.Write(data); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("a stalled write ended with %v", err)
	}
	if _, err := near.Read(make([]byte, 1)); err == nil {
		t.Fatal("the stalled stream stayed open")
	}
}

// TestStreamsLimit enforces maxGuestStreams per guest and frees slots as
// streams close.
func TestStreamsLimit(t *testing.T) {
	// Fill one guest's streams.
	var streams guestStreams
	var ends []func()
	for range maxGuestStreams {
		end, ok := streams.take("loud")
		if !ok {
			t.Fatalf("refused stream %d", len(ends)+1)
		}
		ends = append(ends, end)
	}
	if end, ok := streams.take("loud"); ok || end != nil {
		t.Error("took a stream past the limit")
	}

	// Another guest is served, and an ended stream makes room for one.
	other, ok := streams.take("quiet")
	if !ok {
		t.Fatal("one guest's streams count against another")
	}
	ends[0]()
	if ends[0], ok = streams.take("loud"); !ok {
		t.Error("an ended stream still counts")
	}
	if _, ok := streams.take("loud"); ok {
		t.Error("one ended stream made room for two")
	}

	// Nothing is kept once all end.
	other()
	for _, end := range ends {
		end()
	}
	if len(streams.open) != 0 {
		t.Errorf("still counts %v", streams.open)
	}
}
