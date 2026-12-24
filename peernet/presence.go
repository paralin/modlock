package peernet

import (
	"context"
	"sync"

	"github.com/aperturerobotics/controllerbus/bus"
	"github.com/s4wave/spacewave/net/peer"
	"github.com/s4wave/spacewave/net/signaling"
)

// signalingID names the transport's signaling channel, which carries WebRTC
// offers between peers.
const signalingID = "webrtc"

// presence follows whether a remote peer answers a signaling session with
// this peer. The service tells a listening peer of each session another peer
// opens with it, so the remote answers once it is admitted and listening.
type presence struct {
	// mtx guards the fields below.
	mtx sync.Mutex
	// present is true while the service reports the peer.
	present bool
	// changed closes at the next change of present.
	changed chan struct{}
}

// newPresence constructs a presence that starts absent.
func newPresence() *presence {
	return &presence{changed: make(chan struct{})}
}

// get returns whether the peer is present and a channel that closes at the
// next change.
func (p *presence) get() (bool, <-chan struct{}) {
	p.mtx.Lock()
	defer p.mtx.Unlock()
	return p.present, p.changed
}

// set records whether the peer is present.
func (p *presence) set(present bool) {
	p.mtx.Lock()
	defer p.mtx.Unlock()
	if p.present != present {
		p.present = present
		close(p.changed)
		p.changed = make(chan struct{})
	}
}

// follow records remote's presence at the signaling service of b's transport
// until ctx ends. It holds a signaling session with remote, which the link's
// own dial shares, and opens another when a session ends with its socket.
func (p *presence) follow(ctx context.Context, b bus.Bus, local, remote peer.ID) {
	for ctx.Err() == nil {
		// Hold a session with remote until the service's socket ends it.
		ended := make(chan struct{})
		var once sync.Once
		value, _, ref, err := bus.ExecOneOffTyped[signaling.SignalPeerValue](ctx, b, signaling.NewSignalPeer(signalingID, local, remote), nil, func() {
			once.Do(func() { close(ended) })
		})
		if err != nil {
			return
		}

		// Record each change of presence the session reports.
		session := value.GetValue()
		for open := true; open; {
			epoch, changed := session.GetPresence()
			p.set(epoch != 0)
			select {
			case <-changed:
			case <-ended:
				open = false
			case <-ctx.Done():
				open = false
			}
		}
		ref.Release()
		p.set(false)
	}
}
