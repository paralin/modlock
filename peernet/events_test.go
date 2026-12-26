package peernet

import (
	"context"
	"encoding/binary"
	"net"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/paralin/modlock/controllers"
	"github.com/paralin/modlock/session"
	"github.com/pkg/errors"
	"github.com/s4wave/spacewave/net/link"
	"github.com/s4wave/spacewave/net/peer"
	"github.com/s4wave/spacewave/net/protocol"
)

// TestEventQueue sends the events in order, frees a sender that waits for room
// once the call ends, and ends with the first send that fails.
func TestEventQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Fill the queue, and wait for room.
		ctx, cancel := context.WithCancel(t.Context())
		events, send := queueEvents(ctx)
		event := func(id string) *HostEvent { return &HostEvent{Body: &HostEvent_Joined{Joined: id}} }
		for range eventQueue {
			send(event("queued"))
		}
		freed := make(chan struct{})
		go func() {
			defer close(freed)
			send(event("waiting"))
			send(event("lost"))
		}()
		synctest.Wait()

		// Take them all in order, the one that waited last.
		var got []string
		failed := errors.New("the caller left")
		err := sendEvents(ctx, events, func(event *HostEvent) error {
			got = append(got, event.GetJoined())
			if event.GetJoined() == "waiting" {
				return failed
			}
			return nil
		})
		if !errors.Is(err, failed) || strings.Join(got, " ") != strings.Repeat("queued ", eventQueue)+"waiting" {
			t.Errorf("sent %v, %v", got, err)
		}
		<-freed

		// A full queue does not hold a sender past the call's end.
		for range eventQueue - 1 {
			send(event("queued"))
		}
		blocked := make(chan struct{})
		go func() {
			defer close(blocked)
			send(event("dropped"))
		}()
		synctest.Wait()
		cancel()
		<-blocked
	})
}

// TestSendEventsEnds ends without an error with the call.
func TestSendEventsEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := sendEvents(ctx, nil, nil); err != nil {
		t.Error(err)
	}
}

// TestJoinEvent passes on what the player sees, and not the presence Join
// reports itself.
func TestJoinEvent(t *testing.T) {
	// Forward screens and drop presence and empty events.
	screen := &ScreenFrame{Reset_: true}
	if got := joinEvent(&SessionEvent{Body: &SessionEvent_Screen{Screen: screen}}); got.GetScreen() != screen {
		t.Errorf("passed on %v", got)
	}
	if got := joinEvent(&SessionEvent{Body: &SessionEvent_Present{Present: true}}); got != nil {
		t.Errorf("passed on the presence as %v", got)
	}
	if got := joinEvent(&SessionEvent{}); got != nil {
		t.Errorf("passed on an empty event as %v", got)
	}
}

// TestHostingTakesItsStreams answers the three protocols of a session, to the
// hosting peer only.
func TestHostingTakesItsStreams(t *testing.T) {
	host := &hosting{local: "local"}
	for _, test := range []struct {
		id    protocol.ID
		local peer.ID
		want  int
	}{
		{GameProtocolID, "local", 1}, {SessionProtocolID, "local", 1}, {controllers.FeedProtocolID, "local", 1},
		{ProbeProtocolID, "local", 0}, {GameProtocolID, "other", 0},
	} {
		resolvers, err := host.HandleDirective(t.Context(), asked{directive: link.NewHandleMountedStream(test.id, test.local, "guest")})
		if err != nil || len(resolvers) != test.want {
			t.Errorf("%s to %s: gave %d resolvers, %v; want %d", test.id, test.local, len(resolvers), err, test.want)
		}
	}
}

// TestGameStreamNeedsMessages closes a game stream that carries no messages,
// and does not count it against its guest.
func TestGameStreamNeedsMessages(t *testing.T) {
	host := &hosting{ctx: t.Context(), bus: linklessBus{}}
	for range maxGuestStreams + 1 {
		near, far := net.Pipe()
		err := host.HandleMountedStream(t.Context(), &messageStream{guest: "guest", messages: far})
		if err == nil || !strings.Contains(err.Error(), "carries no messages") {
			t.Fatalf("got %v", err)
		}
		if _, err := near.Write([]byte("a")); err == nil {
			t.Fatal("the refused stream stayed open")
		}
	}
}

// TestGameStreamNeedsTheSession closes the game stream of a guest that names
// another session, without reporting that it joined.
func TestGameStreamNeedsTheSession(t *testing.T) {
	// Send another session's secret.
	host := &hosting{ctx: t.Context(), bus: linklessBus{}, session: 7, events: func(event *HostEvent) { t.Errorf("reported %v", event) }}
	near, far := net.Pipe()
	control, hostControl := net.Pipe()
	defer control.Close()
	if err := host.HandleMountedStream(t.Context(), &messageStream{guest: "guest", messages: &pipeMessages{Conn: far, control: hostControl}}); err != nil {
		t.Fatal(err)
	}
	if _, err := control.Write(binary.BigEndian.AppendUint64(nil, 8)); err != nil {
		t.Fatal(err)
	}

	// The stream ends.
	if n, err := near.Read(make([]byte, 1)); err == nil {
		t.Errorf("read %d bytes from a refused stream", n)
	}
}

// feedCall is a call of Feed.
type feedCall struct {
	controllers.SRPCControllerFeed_FeedStream
	// ctx is the call's context.
	ctx context.Context
}

// Context returns the call's context.
func (c *feedCall) Context() context.Context { return c.ctx }

// TestFeedNeedsAPeer refuses controllers that came over no guest's link.
func TestFeedNeedsAPeer(t *testing.T) {
	if err := (&feedServer{}).Feed(&feedCall{ctx: t.Context()}); err == nil || !strings.Contains(err.Error(), "peer link") {
		t.Errorf("got %v", err)
	}
	if got := peerOf(withPeer(t.Context(), "guest")); got != "guest" {
		t.Errorf("the call came from %q", got)
	}
}

// TestWaitFrame waits for a change or a line and then for the gap between
// frames, and ends with the call during either.
func TestWaitFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// A change or a line starts the gap.
		start := time.Now()
		happened := make(chan struct{})
		close(happened)
		if !waitFrame(t.Context(), happened, nil) || !waitFrame(t.Context(), nil, happened) {
			t.Error("a frame did not follow")
		}
		if took := time.Since(start); took != 2*session.FrameGap {
			t.Errorf("two frames took %v, want %v", took, 2*session.FrameGap)
		}

		// The call ends in the gap, and before a change.
		ctx, cancel := context.WithTimeout(t.Context(), session.FrameGap/2)
		defer cancel()
		if waitFrame(ctx, happened, nil) || waitFrame(ctx, nil, nil) {
			t.Error("a frame followed the call's end")
		}
	})
}
