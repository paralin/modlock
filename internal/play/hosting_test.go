package play

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/paralin/modlock/internal/report"
	"github.com/paralin/modlock/peernet"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm/controllers"
)

// hostStream is a stand-in for the daemon's end of a hosted session.
type hostStream struct {
	peernet.SRPCPeerNet_HostClient
	// sent takes each event the feed sends, unless failed says why none
	// arrives.
	sent   chan *control.HostEvent
	failed error
}

// Send takes one event.
func (s *hostStream) Send(in *peernet.HostInput) error {
	if s.failed != nil {
		return s.failed
	}
	s.sent <- in.GetServer()
	return nil
}

// next returns the next event sent.
func (s *hostStream) next(t *testing.T) *control.HostEvent {
	t.Helper()
	select {
	case event := <-s.sent:
		return event
	case <-time.After(10 * time.Second):
		t.Fatal("the feed sent nothing")
		return nil
	}
}

// joined is the event of a player called name who joins slot 0.
func joined(name string) *control.HostEvent {
	return &control.HostEvent{Body: &control.HostEvent_Joined{Joined: &control.PlayerJoined{Slot: 0, Name: name, SteamId: 7, Generation: 1}}}
}

// chat is the event of a line of chat.
func chat(text string) *control.HostEvent {
	return &control.HostEvent{Body: &control.HostEvent_Chat{Chat: &control.PlayerChat{Name: "Ada", Text: text}}}
}

// TestHostFeedCatchesUpThenFollows sends a daemon that starts hosting late who
// is playing and which controllers the mods watch, then each change, and keeps
// nothing once it stopped.
func TestHostFeedCatchesUpThenFollows(t *testing.T) {
	// The session is under way before the daemon hosts it.
	feed := newHostFeed()
	feed.observe(joined("Ada"))
	feed.observe(chat("too early"))
	feed.observe(&control.HostEvent{Body: &control.HostEvent_ControllersWanted{ControllersWanted: &controllers.ControllerWants{}}})
	stream := &hostStream{sent: make(chan *control.HostEvent, 16)}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ended := make(chan struct{})
	go func() {
		feed.send(ctx, stream)
		close(ended)
	}()

	// It gets the state first. Chat from before it hosted is gone.
	if got := stream.next(t).GetJoined(); got.GetName() != "Ada" {
		t.Errorf("the state starts with %v", got)
	}
	for event := stream.next(t); event.GetControllersWanted() == nil; event = stream.next(t) {
		if event.GetChat() != nil {
			t.Errorf("the state holds %v", event)
		}
	}

	// Then it gets each change a guest sees, and no other.
	feed.observe(&control.HostEvent{Body: &control.HostEvent_Log{Log: &control.ModLog{Text: "private"}}})
	feed.observe(chat("hello"))
	if got := stream.next(t).GetChat(); got.GetText() != "hello" {
		t.Errorf("after the state came %v", got)
	}

	// Once it stops hosting, nothing is kept for it.
	cancel()
	<-ended
	feed.observe(chat("nobody listens"))
	if len(feed.queue) != 0 || feed.sending {
		t.Errorf("the feed still holds %v", feed.queue)
	}
}

// TestHostFeedStopsWithItsStream ends once the daemon takes no more.
func TestHostFeedStopsWithItsStream(t *testing.T) {
	feed := newHostFeed()
	feed.observe(joined("Ada"))
	feed.send(t.Context(), &hostStream{failed: errors.New("the daemon left")})
	if len(feed.queue) != 0 || feed.sending {
		t.Errorf("the feed still holds %v", feed.queue)
	}
}

// TestGatherChoosesWhoPlays follows this PC's controllers for a session alone,
// and every player's interface for one with friends.
func TestGatherChoosesWhoPlays(t *testing.T) {
	for _, test := range []struct {
		name   string
		opts   Options
		guests bool
	}{
		{"alone", Options{}, false},
		{"host", Options{ByCode: true}, true},
		{"lobby", Options{Lobby: true}, true},
	} {
		share := newSharing(t.Context(), &test.opts, func(report.Report) {})
		if (share.feed != nil) != test.guests || share.hub == nil {
			t.Fatalf("%s gathered feed=%v hub=%v", test.name, share.feed != nil, share.hub != nil)
		}

		// Guests see who joined before they came.
		if test.guests {
			share.observe(joined("Ada"))
			if state := share.feed.screens.Snapshot(); len(state) == 0 {
				t.Errorf("%s kept nothing for the guests", test.name)
			}
		}
	}
}
