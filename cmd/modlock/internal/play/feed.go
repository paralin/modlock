package play

import (
	"context"
	"sync"

	modcli "github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/peernet"
	"github.com/paralin/modlock/session"
	"github.com/paralin/modlock/src/host_app/control"
)

// hostFeed keeps every player's interface from the session's first event, so
// a daemon that starts hosting later gets the whole state, then each change
// and each chat line.
type hostFeed struct {
	// mu guards the fields below.
	mu sync.Mutex
	// screens holds every player's interface.
	screens *session.Screens
	// queue holds the events the daemon has yet to receive, once sending.
	queue []*control.HostEvent
	// wanted is the latest set of watched controllers, which a restarted
	// stream needs to read the right devices.
	wanted *control.HostEvent
	// sending is true once send took the state.
	sending bool
	// wake holds a token while queue may have events.
	wake chan struct{}
}

// newHostFeed returns a feed with no players.
func newHostFeed() *hostFeed {
	return &hostFeed{screens: session.NewScreens(0), wake: make(chan struct{}, 1)}
}

// observe follows the players, interfaces and chat in event.
func (f *hostFeed) observe(event *modcli.Event) {
	// Take only the events that change what a guest sees.
	host := event.GetHost()
	if host.GetJoined() == nil && host.GetLeft() == nil && host.GetUi() == nil && host.GetChat() == nil &&
		host.GetStarted() == nil && host.GetServiceApplied() == nil && host.GetControllersWanted() == nil && host.GetPaused() == nil {
		return
	}

	// Keep the state, and queue the change once sending.
	f.mu.Lock()
	defer f.mu.Unlock()
	f.screens.Handle(host)
	if host.GetControllersWanted() != nil {
		f.wanted = host
	}
	if f.sending {
		f.queue = append(f.queue, host)
		f.signal()
	}
}

// signal wakes send. Callers hold mu.
func (f *hostFeed) signal() {
	select {
	case f.wake <- struct{}{}:
	default:
	}
}

// send sends the daemon the whole state, then each change, until ctx ends or
// the stream fails.
func (f *hostFeed) send(ctx context.Context, stream peernet.SRPCPeerNet_HostClient) {
	// Start from the state so far.
	f.mu.Lock()
	f.queue, f.sending = f.screens.Snapshot(), true
	if f.wanted != nil {
		f.queue = append(f.queue, f.wanted)
	}
	f.signal()
	f.mu.Unlock()
	defer f.stop()

	// Send each batch as it arrives.
	for {
		select {
		case <-ctx.Done():
			return
		case <-f.wake:
		}
		f.mu.Lock()
		batch := f.queue
		f.queue = nil
		f.mu.Unlock()
		for _, event := range batch {
			if stream.Send(&peernet.HostInput{Body: &peernet.HostInput_Server{Server: event}}) != nil {
				return
			}
		}
	}
}

// stop drops the queue once nothing sends it.
func (f *hostFeed) stop() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queue, f.sending = nil, false
}
