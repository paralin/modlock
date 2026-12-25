package peernet

import (
	"bytes"
	"net"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/s4wave/spacewave/net/link"
	"github.com/s4wave/spacewave/net/peer"
	"github.com/s4wave/spacewave/net/protocol"
	"github.com/s4wave/spacewave/net/stream"
)

// pipeMessages is a message stream over an in-memory pipe, which keeps each
// write whole.
type pipeMessages struct {
	net.Conn
	// control is the reliable stream beside the messages.
	control net.Conn
}

// Control returns the reliable stream.
func (p *pipeMessages) Control() stream.Stream { return p.control }

// messageStream is a stream of messages mounted from guest.
type messageStream struct {
	link.MountedStream
	// guest is the peer that opened the stream.
	guest peer.ID
	// messages is the local end.
	messages stream.Stream
}

// GetStream returns the local end.
func (m *messageStream) GetStream() stream.Stream { return m.messages }

// GetProtocolID names the game protocol.
func (m *messageStream) GetProtocolID() protocol.ID { return GameProtocolID }

// GetPeerID returns the guest.
func (m *messageStream) GetPeerID() peer.ID { return m.guest }

// TestAwaitEcho measures the round trip of the packet it sent, past the late
// echo of an earlier one, and gives up on a peer that does not answer.
func TestAwaitEcho(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// The peer answers late, with an old packet first.
		near, far := net.Pipe()
		defer far.Close()
		messages := &pipeMessages{Conn: near}
		go func() {
			time.Sleep(30 * time.Millisecond)
			_, _ = far.Write([]byte("mlprobe1 old"))
			_, _ = far.Write([]byte("mlprobe1 new"))
		}()
		buf := make([]byte, 64)
		if rtt, err := awaitEcho(t.Context(), messages, []byte("mlprobe1 new"), buf, time.Now()); err != nil || rtt != 30*time.Millisecond {
			t.Errorf("measured %v, %v; want 30ms", rtt, err)
		}

		// Without an answer it closes the stream after the wait.
		start := time.Now()
		_, err := awaitEcho(t.Context(), messages, []byte("mlprobe1 next"), buf, start)
		if err == nil || !strings.Contains(err.Error(), "did not answer") || time.Since(start) != probeWait {
			t.Errorf("ended with %v after %v, want %v", err, time.Since(start), probeWait)
		}
		if _, err := far.Write([]byte("late")); err == nil {
			t.Error("the stream stayed open")
		}
	})
}

// TestEcho returns probe packets and nothing else, and closes a stream left
// open at its limit.
func TestEcho(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Send something else, then a probe packet.
		near, far := net.Pipe()
		echo := NewEcho("local")
		if err := echo.HandleMountedStream(t.Context(), &messageStream{messages: &pipeMessages{Conn: far}}); err != nil {
			t.Fatal(err)
		}
		start, packet := time.Now(), append(bytes.Clone(probeMagic), 1)
		for _, message := range [][]byte{[]byte("hello"), packet} {
			if _, err := near.Write(message); err != nil {
				t.Fatal(err)
			}
		}
		buf := make([]byte, 64)
		if n, err := near.Read(buf); err != nil || !bytes.Equal(buf[:n], packet) {
			t.Errorf("the echo answered %q, %v", buf[:n], err)
		}

		// Leave the stream open.
		if n, err := near.Read(buf); err == nil || time.Since(start) != echoLimit {
			t.Errorf("read %q, %v after %v; want the stream closed at %v", buf[:n], err, time.Since(start), echoLimit)
		}
	})
}

// TestEchoRefuses takes only probe streams to its own peer, and only ones that
// carry messages.
func TestEchoRefuses(t *testing.T) {
	echo := NewEcho("local")
	for name, test := range map[string]struct {
		id    protocol.ID
		local peer.ID
		want  int
	}{
		"probe":         {ProbeProtocolID, "local", 1},
		"another peer":  {ProbeProtocolID, "other", 0},
		"game protocol": {GameProtocolID, "local", 0},
	} {
		resolvers, err := echo.HandleDirective(t.Context(), asked{directive: link.NewHandleMountedStream(test.id, test.local, "guest")})
		if err != nil || len(resolvers) != test.want {
			t.Errorf("%s: gave %d resolvers, %v; want %d", name, len(resolvers), err, test.want)
		}
	}
	near, far := net.Pipe()
	defer near.Close()
	defer far.Close()
	if err := echo.HandleMountedStream(t.Context(), &messageStream{messages: far}); err == nil {
		t.Error("the echo took a stream without messages")
	}
}
