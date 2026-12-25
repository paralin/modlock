package controllers

import (
	"context"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aperturerobotics/starpc/srpc"
	"github.com/paralin/modlock/src/host_app/control"
	pb "github.com/paralin/modlock/src/wasm/controllers"
)

// TestHubBindsOwnSlot tries to feed another player's slot: a guest
// whose game connects as slot 2 streams while slot 1 is watched, a peer with
// no game stream streams, and the host's own feed streams. Only the host's
// own player and the guest's own slot receive frames; the rest are dropped
// and told they are unwanted, and a stream that ends ends its slot.
func TestHubBindsOwnSlot(t *testing.T) {
	var events []*pb.ControllerFrames
	hub := NewHub(func(frames *pb.ControllerFrames) { events = append(events, frames) })
	want := func(wants ...*pb.ControllerWant) { hub.Wanted(&pb.ControllerWants{Wants: wants}) }
	frame := &pb.ControllerFrame{Epoch: 1, Full: true}

	// The host player connects from loopback, the guest through its
	// forward socket, and slot 1 alone is watched.
	guest, stranger := "guest", "stranger"
	release := hub.Forward(guest, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 40002})
	hub.Joined(1, "127.0.0.1:27005", 0)
	hub.Joined(2, "127.0.0.1:40002", 0)
	want(&pb.ControllerWant{Player: 1, Epoch: 7})
	own, theirs, none := hub.Open(""), hub.Open(guest), hub.Open(stranger)
	if want := own.Want(); want.GetPlayer() != 1 || want.GetEpoch() != 7 {
		t.Fatalf("host player bound to %v", want)
	}
	if want := theirs.Want(); want.GetPlayer() != 2 || want.GetEpoch() != 0 {
		t.Fatalf("guest bound to %v", want)
	}
	if want := none.Want(); want.GetPlayer() != -1 || want.GetEpoch() != 0 {
		t.Fatalf("stranger bound to %v", want)
	}

	// The guest's and stranger's frames reach no one; the host's own reach
	// slot 1.
	_ = theirs.Frame(frame)
	_ = none.Frame(frame)
	_ = own.Frame(frame)
	if len(events) != 1 || events[0].GetPlayer() != 1 || len(events[0].GetFrames()) != 1 {
		t.Fatalf("events after the frames: %v", events)
	}

	// Once slot 2 is watched the guest feeds it, and only it.
	want(&pb.ControllerWant{Player: 1, Epoch: 7}, &pb.ControllerWant{Player: 2, Epoch: 8})
	_ = theirs.Frame(frame)
	if last := events[len(events)-1]; last.GetPlayer() != 2 {
		t.Fatalf("guest frame went to %d", last.GetPlayer())
	}

	// The guest's game stream ending unbinds it and ends slot 2's stream.
	events = nil
	release()
	if theirs.Want().GetPlayer() != -1 || len(events) != 1 || !events[0].GetEnded() || events[0].GetPlayer() != 2 {
		t.Fatalf("after release: slot %d, events %v", theirs.Want().GetPlayer(), events)
	}
	_ = theirs.Frame(frame)
	if len(events) != 1 {
		t.Fatalf("unbound guest fed: %v", events)
	}

	// Closing the host's feed ends slot 1's stream.
	own.Close()
	if last := events[len(events)-1]; !last.GetEnded() || last.GetPlayer() != 1 {
		t.Fatalf("after close: %v", events)
	}
}

// TestHubBindsVerifiedAccount tries to feed a directly connected player's
// slot: a guest the server verified as account 76 feeds the slot signed in to
// 76, a guest naming no account and one verified as another feed nothing,
// and dropping the member unbinds it and ends the slot's stream.
func TestHubBindsVerifiedAccount(t *testing.T) {
	var events []*pb.ControllerFrames
	hub := NewHub(func(frames *pb.ControllerFrames) { events = append(events, frames) })
	hub.Joined(4, "203.0.113.9:27005", 76)
	hub.Joined(5, "198.51.100.2:27005", 77)
	hub.Wanted(&pb.ControllerWants{Wants: []*pb.ControllerWant{{Player: 4, Epoch: 2}, {Player: 5, Epoch: 3}}})
	hub.Members(map[string]uint64{"guest": 76, "other": 78})
	theirs, stranger, other := hub.Open("guest"), hub.Open("stranger"), hub.Open("other")
	if want := theirs.Want(); want.GetPlayer() != 4 || want.GetEpoch() != 2 {
		t.Fatalf("member bound to %v", want)
	}
	for _, feed := range []*Feed{stranger, other} {
		if feed.Want().GetPlayer() != -1 {
			t.Fatalf("%s bound to %v", feed.guest, feed.Want())
		}
		_ = feed.Frame(&pb.ControllerFrame{Epoch: 3, Full: true})
	}
	if len(events) != 0 {
		t.Fatalf("frames from unbound feeds: %v", events)
	}

	// Dropping the member ends slot 4's stream.
	hub.Members(nil)
	if theirs.Want().GetPlayer() != -1 || len(events) != 1 || !events[0].GetEnded() || events[0].GetPlayer() != 4 {
		t.Fatalf("after the roster change: slot %d, events %v", theirs.Want().GetPlayer(), events)
	}
}

// TestHubFollowsTheServer binds a slot as the server reports a player who joins
// it, never for a bot, watches it, and frees it as they leave.
func TestHubFollowsTheServer(t *testing.T) {
	hub := NewHub(func(*pb.ControllerFrames) {})
	feed := hub.Open("")
	join := func(slot int32, steamID uint64) {
		hub.Follow(&control.HostEvent{Body: &control.HostEvent_Joined{Joined: &control.PlayerJoined{Slot: slot, Address: "loopback", SteamId: steamID}}})
	}
	join(0, 0)
	if got := feed.Want().GetPlayer(); got != -1 {
		t.Fatalf("bound to the bot in slot %d", got)
	}
	join(1, 76)
	hub.Follow(&control.HostEvent{Body: &control.HostEvent_ControllersWanted{ControllersWanted: &pb.ControllerWants{Wants: []*pb.ControllerWant{{Player: 1, Epoch: 3}}}}})
	if want := feed.Want(); want.GetPlayer() != 1 || want.GetEpoch() != 3 {
		t.Fatalf("the player is bound as %v", want)
	}
	hub.Follow(&control.HostEvent{Body: &control.HostEvent_Left{Left: &control.PlayerLeft{Slot: 1}}})
	if got := feed.Want().GetPlayer(); got != -1 {
		t.Fatalf("still bound to slot %d", got)
	}
}

// TestHubServeSendsChanges sees Serve send the current want, then
// each change, and stop when its context ends.
func TestHubServeSendsChanges(t *testing.T) {
	hub := NewHub(func(*pb.ControllerFrames) {})
	hub.Joined(3, "loopback", 0)
	feed := hub.Open("")

	// Serve into a channel, which first sees slot 3 unwatched.
	ctx, cancel := context.WithCancel(context.Background())
	sent := make(chan *pb.ControllerWant, 8)
	done := make(chan error, 1)
	go func() {
		done <- feed.Serve(ctx, func(w *pb.ControllerWant) error { sent <- w; return nil })
	}()
	next := func() *pb.ControllerWant {
		select {
		case w := <-sent:
			return w
		case <-time.After(2 * time.Second):
			t.Fatal("no want sent")
			return nil
		}
	}
	if w := next(); w.GetPlayer() != 3 || w.GetEpoch() != 0 {
		t.Fatalf("first want: %v", w)
	}

	// A watch sends its epoch.
	hub.Wanted(&pb.ControllerWants{Wants: []*pb.ControllerWant{{Player: 3, Epoch: 4}}})
	if w := next(); w.GetPlayer() != 3 || w.GetEpoch() != 4 {
		t.Fatalf("watched want: %v", w)
	}

	// A binding at the same epoch is sent with it, and an unchanged want is
	// not sent again.
	bound := &pb.ControllerWant{Player: 3, Epoch: 4, Binding: &pb.CommandBinding{Marker: new(uint64(1 << 41))}}
	hub.Wanted(&pb.ControllerWants{Wants: []*pb.ControllerWant{bound}})
	if w := next(); w.GetEpoch() != 4 || w.GetBinding().GetMarker() != 1<<41 {
		t.Fatalf("bound want: %v", w)
	}
	hub.Wanted(&pb.ControllerWants{Wants: []*pb.ControllerWant{bound.CloneVT()}})
	select {
	case w := <-sent:
		t.Fatalf("unchanged want sent again: %v", w)
	case <-time.After(50 * time.Millisecond):
	}

	// Ending the context ends serve.
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// TestFrameLimitsEndOnlyTheirFeed streams two guests to a server. A frame over
// the size limit, or frames faster than a reader sends them, end the feed that
// sent them and its slot's stream, and the other guest's frames still arrive.
func TestFrameLimitsEndOnlyTheirFeed(t *testing.T) {
	large := &pb.ControllerFrame{Epoch: 1, Reason: strings.Repeat("a", maxFrameSize)}
	for name, flood := range map[string][]*pb.ControllerFrame{
		"size": {large},
		"rate": slices.Repeat([]*pb.ControllerFrame{{Epoch: 1}}, 3*frameBurst),
	} {
		t.Run(name, func(t *testing.T) {
			// Watch both guests' slots.
			var mu sync.Mutex
			got := map[int32]int{}
			ended := make(chan int32, 2)
			hub := NewHub(func(frames *pb.ControllerFrames) {
				mu.Lock()
				defer mu.Unlock()
				got[frames.GetPlayer()] += len(frames.GetFrames())
				if frames.GetEnded() {
					ended <- frames.GetPlayer()
				}
			})
			hub.Joined(1, "203.0.113.9:27005", 71)
			hub.Joined(2, "198.51.100.2:27005", 72)
			hub.Members(map[string]uint64{"loud": 71, "quiet": 72})
			hub.Wanted(&pb.ControllerWants{Wants: []*pb.ControllerWant{{Player: 1, Epoch: 1}, {Player: 2, Epoch: 1}}})
			quiet := hub.Open("quiet")

			// Flood the first guest's stream until the server ends it.
			strm, err := feedClient(t, hub, "loud").Feed(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer strm.Close()
			for _, frame := range flood {
				if strm.Send(frame) != nil {
					break
				}
			}
			select {
			case slot := <-ended:
				if slot != 1 {
					t.Fatalf("slot %d ended, want 1", slot)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the feed did not end")
			}

			// Feed the second guest after it.
			if err := quiet.Frame(&pb.ControllerFrame{Epoch: 1, Full: true}); err != nil {
				t.Fatal(err)
			}
			mu.Lock()
			defer mu.Unlock()
			if got[2] != 1 || got[1] >= len(flood) {
				t.Fatalf("frames by slot: %v", got)
			}
		})
	}
}

// guestFeed serves the ControllerFeed for one guest, as a server does with
// the peer its transport authenticated.
type guestFeed struct {
	// hub takes the guest's frames.
	hub *Hub
	// guest identifies the guest.
	guest string
}

// Feed binds the stream to the guest.
func (g guestFeed) Feed(strm SRPCControllerFeed_FeedStream) error {
	return g.hub.ServeFeed(g.guest, strm)
}

// feedClient returns guest's client of a server that feeds hub.
func feedClient(t *testing.T, hub *Hub, guest string) SRPCControllerFeedClient {
	t.Helper()
	mux := srpc.NewMux()
	if err := SRPCRegisterControllerFeed(mux, guestFeed{hub: hub, guest: guest}); err != nil {
		t.Fatal(err)
	}
	return NewSRPCControllerFeedClient(srpc.NewClient(srpc.NewServerPipe(srpc.NewServer(mux))))
}

// TestFeedCarriesAGuestsDevices runs FeedHost against a server's ServeFeed
// with the virtual devices: nothing reaches the guest's slot until a mod
// watches it, and then the watch's epoch gets a full device set that lists
// the virtual gamepad.
func TestFeedCarriesAGuestsDevices(t *testing.T) {
	// A server whose slot 2 connects through the guest's forwarding socket.
	testSDL(t)
	t.Setenv(VirtualEnv, "1")
	frames := make(chan *pb.ControllerFrames, 256)
	hub := NewHub(func(f *pb.ControllerFrames) {
		select {
		case frames <- f:
		default:
		}
	})
	defer hub.Forward("guest", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 40002})()
	hub.Joined(2, "127.0.0.1:40002", 0)
	client := feedClient(t, hub, "guest")

	// The guest's client feeds while unwatched, and nothing arrives.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Wait for the feed's reader to close its devices before the next test,
	// which shares SDL's event queue.
	fed := make(chan struct{})
	go func() {
		defer close(fed)
		FeedHost(ctx, client, nil)
	}()
	defer func() {
		cancel()
		<-fed
	}()
	select {
	case f := <-frames:
		t.Fatalf("frames before a watch: %v", f)
	case <-time.After(300 * time.Millisecond):
	}

	// A watch of slot 2 brings its epoch's full device set with the gamepad,
	// after the frame that says the reader is opening.
	hub.Wanted(&pb.ControllerWants{Wants: []*pb.ControllerWant{{Player: 2, Epoch: 5}}})
	for {
		select {
		case f := <-frames:
			first := f.GetFrames()[0]
			if f.GetPlayer() != 2 || first.GetEpoch() != 5 || !first.GetFull() ||
				first.GetReader() != pb.ControllerReader_CONTROLLER_READER_READING {
				continue
			}
			for _, info := range first.GetAdded() {
				if info.GetName() == "Modlock virtual gamepad" {
					return
				}
			}
			t.Fatalf("the full frame lists no virtual gamepad: %v", first)
		case <-ctx.Done():
			t.Fatal("no full frame for the watch")
		}
	}
}
