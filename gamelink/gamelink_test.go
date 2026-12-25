package gamelink

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/s4wave/spacewave/net/stream"
)

// TestGameLink walks two guests through admission to one game server, checks
// that the server sees each as its own client, and ends one whose host link
// closes.
func TestGameLink(t *testing.T) {
	// Run a game server that answers each packet to its sender.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	server, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	server.SetDeadline(time.Now().Add(5 * time.Second))
	target := server.LocalAddr().(*net.UDPAddr)

	// Each guest reaches the server from its own source.
	sources := make(map[string]string)
	var first *Client
	var firstHost stream.MessageStream
	for _, payload := range []string{"player one", "player two"} {
		client, host, source := joinGame(ctx, t, server, target, payload)
		if first == nil {
			first, firstHost = client, host
		}
		if other, ok := sources[source]; ok {
			t.Fatalf("%q and %q share the source %s", payload, other, source)
		}
		sources[source] = payload
	}

	// A host whose link closes under a playing game ends the guest's
	// endpoint with ErrLinkLost, not the link's own EOF.
	firstHost.Close()
	select {
	case <-first.Done():
	case <-ctx.Done():
		t.Fatal("endpoint outlived its host link")
	}
	if err := first.Wait(); !errors.Is(err, ErrLinkLost) {
		t.Fatalf("closed host link: %v", err)
	}
}

// TestAdmissionRefused checks that a host that no longer runs the generation
// refuses the session by closing the stream.
func TestAdmissionRefused(t *testing.T) {
	// Close the stream once the request has arrived.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	refused, closer := net.Pipe()
	defer refused.Close()
	go func() {
		_, _ = io.ReadFull(closer, make([]byte, 8))
		closer.Close()
	}()

	// The guest reads that as a refusal.
	if err := requestAdmission(ctx, refused, 42); !errors.Is(err, ErrRefused) {
		t.Fatalf("closed admission: %v", err)
	}
}

// TestAdmissionCanceled checks that a guest whose host never answers stops
// when its caller cancels.
func TestAdmissionCanceled(t *testing.T) {
	// Ask a host that will not answer.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	guest, host := net.Pipe()
	defer guest.Close()
	defer host.Close()
	done := make(chan error, 1)
	go func() { done <- requestAdmission(ctx, guest, 42) }()

	// Cancel once the host has the request.
	if _, err := io.ReadFull(host, make([]byte, 8)); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("pending admission: %v", err)
	}
}

// TestQuietGameLeaves checks that a game that stops sending leaves, and that
// one still sending stays.
func TestQuietGameLeaves(t *testing.T) {
	// Watch a game that has sent nothing yet.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	local := &arrivalStream{sent: make(chan struct{}), arrived: make(chan struct{})}
	left := make(chan struct{})
	go local.watchQuiet(ctx, 50*time.Millisecond, func() { close(left) })
	time.Sleep(100 * time.Millisecond)

	// Steady packets keep the game.
	local.last.Store(time.Now().UnixNano())
	close(local.sent)
	for range 5 {
		time.Sleep(20 * time.Millisecond)
		local.last.Store(time.Now().UnixNano())
	}
	select {
	case <-left:
		t.Fatal("left while sending")
	default:
	}

	// Silence ends it, as unanswered since no server packet arrived.
	select {
	case <-left:
	case <-time.After(time.Second):
		t.Fatal("quiet game did not leave")
	}
	if err := local.quietCause(); !errors.Is(err, ErrUnanswered) {
		t.Fatalf("quiet cause %v", err)
	}
}

// joinGame admits one guest to the server over a stream pipe, sends payload
// from its game, checks the reply, and returns the guest's endpoint, the
// host's end of the link and the source the server saw.
func joinGame(ctx context.Context, t *testing.T, server *net.UDPConn, target *net.UDPAddr, payload string) (*Client, stream.MessageStream, string) {
	// The host accepts the generation it runs and forwards the guest.
	t.Helper()
	upstream, downstream := stream.NewMessagePipe(1200)
	go func() {
		generation, err := ReadGeneration(ctx, upstream.Control())
		if err != nil || generation != 42 {
			t.Errorf("generation %d: %v", generation, err)
			upstream.Close()
			return
		}
		_ = Forward(ctx, target, upstream, func(*net.UDPAddr) error { return AcceptGeneration(ctx, upstream.Control()) })
	}()

	// The guest asks for that generation and opens its endpoint.
	if err := requestAdmission(ctx, downstream.Control(), 42); err != nil {
		t.Fatal(err)
	}
	client, err := Open(ctx, downstream)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)

	// The game sends through the endpoint, which reports its arrival.
	game, err := net.Dial("udp4", client.Address())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { game.Close() })
	game.SetDeadline(time.Now().Add(5 * time.Second))

	// The server receives the packet.
	if _, err := game.Write([]byte(payload)); err != nil {
		t.Fatal(err)
	}
	packet := make([]byte, 128)
	n, source, err := server.ReadFromUDP(packet)
	if err != nil || string(packet[:n]) != payload {
		t.Fatalf("server read %q: %v", packet[:n], err)
	}
	select {
	case <-client.Arrived():
		t.Fatal("arrived before the server answered")
	default:
	}

	// The server's reply reaches only this game.
	if _, err := server.WriteToUDP([]byte("ack "+payload), source); err != nil {
		t.Fatal(err)
	}
	n, err = game.Read(packet)
	if err != nil || string(packet[:n]) != "ack "+payload {
		t.Fatalf("game read %q: %v", packet[:n], err)
	}
	<-client.Arrived()
	return client, upstream, source.String()
}
