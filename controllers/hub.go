package controllers

import (
	"context"
	"maps"
	"net"
	"slices"
	"sync"

	"github.com/paralin/modlock/src/host_app/control"
	pb "github.com/paralin/modlock/src/wasm/controllers"
)

// Hub binds each controller stream on a game server to the one player whose
// game connection it may feed, passes that player's frames to the server, and
// tells each stream the epoch the server's mods watch its player at.
//
// A guest's stream feeds the slot whose client connects from one of the
// sockets the server bound to forward that guest's game stream, as the
// server reports when the player joins, or, for a game that connects to the
// server directly, the slot whose Steam account the server's own authority
// verified as the guest's. A frame names no player, so no guest can feed
// another's slot. The host's own player, fed by a stream with no guest, is
// the slot connecting from a loopback address that forwards no guest.
//
// The program that runs the server owns the Hub: it reports joins, leaves and
// the watched players from the server, each forwarding socket from its game
// links, each guest's verified account when it has one, and opens a Feed for
// each controller stream it accepts.
type Hub struct {
	// send receives each player's frames, and the end of their stream.
	send func(*pb.ControllerFrames)

	// mu guards the fields below.
	mu sync.Mutex
	// players maps each joined player's slot to its client.
	players map[int32]client
	// wants maps each watched slot to the server's want for it.
	wants map[int32]*pb.ControllerWant
	// forwards maps each guest to the addresses of the sockets that forward
	// its game streams, each counted by its open streams.
	forwards map[string]map[string]int
	// members maps each guest to the Steam account the server verified as
	// theirs.
	members map[string]uint64
	// feeds holds the open controller streams.
	feeds map[*Feed]struct{}
}

// client is a joined player's client as the server reports it.
type client struct {
	// address is where the client connects from.
	address string
	// steamID is the client's Steam account, zero when unknown.
	steamID uint64
}

// Feed is one controller stream: a guest's, or the host player's own when
// its guest is empty.
type Feed struct {
	// hub binds the feed.
	hub *Hub
	// guest identifies the guest's peer, or is empty for the host's own player.
	guest string
	// changed holds a token when the feed's want may have changed.
	changed chan struct{}
	// bound is the slot the feed's frames go to, or -1, guarded by the hub.
	bound int32
}

// NewHub returns a hub that passes each bound player's frames, and the end
// of each player's stream, to send. send runs under the hub's lock, so it
// must not call the hub.
func NewHub(send func(*pb.ControllerFrames)) *Hub {
	return &Hub{
		send:     send,
		players:  make(map[int32]client),
		wants:    make(map[int32]*pb.ControllerWant),
		forwards: make(map[string]map[string]int),
		members:  make(map[string]uint64),
		feeds:    make(map[*Feed]struct{}),
	}
}

// Joined records that the client in slot connects from address, its
// ip:port or the engine's "loopback", signed in to steamID, the account the
// engine authenticated or zero. A bot, with neither, is forgotten, so no
// stream may feed its slot.
func (h *Hub) Joined(slot int32, address string, steamID uint64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if address == "" && steamID == 0 {
		delete(h.players, slot)
	} else {
		h.players[slot] = client{address: address, steamID: steamID}
	}
	h.rebind()
}

// Left forgets the player in slot.
func (h *Hub) Left(slot int32) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.players, slot)
	h.rebind()
}

// Wanted replaces the watched players with wants, the server's latest list.
func (h *Hub) Wanted(wants *pb.ControllerWants) {
	// Take the list, then tell each feed.
	h.mu.Lock()
	defer h.mu.Unlock()
	clear(h.wants)
	for _, want := range wants.GetWants() {
		h.wants[want.GetPlayer()] = want
	}
	h.rebind()
}

// Follow passes hub the server events that bind controller streams: a join
// that gives a slot's address, a leave that frees it, and the set of watched
// players. A join with no Steam ID is a bot, whose slot no stream may feed.
func (h *Hub) Follow(event *control.HostEvent) {
	switch {
	case event.GetJoined() != nil:
		joined := event.GetJoined()
		address := joined.GetAddress()
		if joined.GetSteamId() == 0 {
			address = ""
		}
		h.Joined(joined.GetSlot(), address, joined.GetSteamId())
	case event.GetLeft() != nil:
		h.Left(event.GetLeft().GetSlot())
	case event.GetControllersWanted() != nil:
		h.Wanted(event.GetControllersWanted())
	}
}

// Members replaces the guests whose Steam accounts the server's own
// authority verified, such as its lobby's roster, with members, from guest
// to account. A member's stream feeds the slot signed in to its account, for
// a game that connects without a forwarding socket.
func (h *Hub) Members(members map[string]uint64) {
	// Replace the accounts, then rebind each feed to its slot.
	h.mu.Lock()
	defer h.mu.Unlock()
	clear(h.members)
	for guest, steamID := range members {
		if steamID != 0 {
			h.members[guest] = steamID
		}
	}
	h.rebind()
}

// Forward records that a socket at local forwards guest's game stream, and
// returns the call that forgets it once the stream ends.
func (h *Hub) Forward(guest string, local *net.UDPAddr) func() {
	// Count the socket under its guest.
	addr := local.String()
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.forwards[guest] == nil {
		h.forwards[guest] = make(map[string]int)
	}
	h.forwards[guest][addr]++
	h.rebind()

	// Forget it once its stream ends.
	return func() {
		// Drop the socket's count, and the guest once it has none.
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.forwards[guest][addr]--; h.forwards[guest][addr] == 0 {
			delete(h.forwards[guest], addr)
		}
		if len(h.forwards[guest]) == 0 {
			delete(h.forwards, guest)
		}
		h.rebind()
	}
}

// Open starts a controller stream for guest, or for the host's own player
// when guest is empty. The caller closes it when the stream ends.
func (h *Hub) Open(guest string) *Feed {
	// Add the feed, then bind it to its slot.
	feed := &Feed{hub: h, guest: guest, changed: make(chan struct{}, 1), bound: -1}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.feeds[feed] = struct{}{}
	h.rebind()
	return feed
}

// Close ends the feed's stream, ending its player's stream at the server.
func (f *Feed) Close() {
	// Drop the feed, then end its slot's stream.
	h := f.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.feeds, f)
	h.bind(f, -1)
}

// Want returns the feed's want: its slot, or -1, with the epoch the mods
// watch it at, zero when they do not, and their command binding.
func (f *Feed) Want() *pb.ControllerWant {
	// Read the slot and its want together.
	h := f.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	if f.bound < 0 {
		return &pb.ControllerWant{Player: -1}
	}
	want := h.wants[f.bound]
	return &pb.ControllerWant{Player: f.bound, Epoch: want.GetEpoch(), Binding: want.GetBinding()}
}

// Frame passes a frame from the feed to its slot's player while the mods
// watch them, and drops it otherwise.
func (f *Feed) Frame(frame *pb.ControllerFrame) {
	// Drop a frame for no slot or an unwatched one.
	h := f.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	if f.bound < 0 || h.wants[f.bound].GetEpoch() == 0 {
		return
	}

	// Pass it to the slot's player.
	h.send(&pb.ControllerFrames{Player: f.bound, Frames: []*pb.ControllerFrame{frame}})
}

// Serve sends the feed's want to want each time it changes, starting with
// the current one, until ctx ends or want fails.
func (f *Feed) Serve(ctx context.Context, want func(*pb.ControllerWant) error) error {
	sent := &pb.ControllerWant{Player: -2}
	for {
		if next := f.Want(); !next.EqualVT(sent) {
			sent = next
			if err := want(sent); err != nil {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-f.changed:
		}
	}
}

// rebind binds every feed to its slot after a change. Callers hold mu.
func (h *Hub) rebind() {
	for feed := range h.feeds {
		h.bind(feed, h.slotOf(feed))
		select {
		case feed.changed <- struct{}{}:
		default:
		}
	}
}

// bind moves feed to slot, ending the stream of the slot it fed before.
// Callers hold mu.
func (h *Hub) bind(feed *Feed, slot int32) {
	if feed.bound == slot {
		return
	}
	if feed.bound >= 0 {
		h.send(&pb.ControllerFrames{Player: feed.bound, Ended: true})
	}
	feed.bound = slot
}

// slotOf returns the slot feed may feed, or -1: for a guest, the lowest slot
// connecting through one of its sockets or signed in to its verified
// account; for the host's own player, the lowest connecting from loopback
// through no guest's socket. Callers hold mu.
func (h *Hub) slotOf(feed *Feed) int32 {
	member := h.members[feed.guest]
	for _, slot := range slices.Sorted(maps.Keys(h.players)) {
		player := h.players[slot]
		if feed.guest != "" {
			if h.forwards[feed.guest][player.address] > 0 || (member != 0 && player.steamID == member) {
				return slot
			}
			continue
		}
		if h.local(player.address) {
			return slot
		}
	}
	return -1
}

// local reports whether addr is a loopback address that forwards no guest,
// including the engine's "loopback" for a client in its own process. Callers
// hold mu.
func (h *Hub) local(addr string) bool {
	// Take a loopback address only.
	if addr == "loopback" {
		return true
	}
	ap, err := net.ResolveUDPAddr("udp", addr)
	if err != nil || !ap.IP.IsLoopback() {
		return false
	}

	// Refuse an address one of the guests' sockets connects from.
	for _, sockets := range h.forwards {
		if sockets[addr] > 0 {
			return false
		}
	}
	return true
}
