package peernet

import (
	"context"
	"sync"
	"time"

	"github.com/aperturerobotics/controllerbus/bus"
	"github.com/paralin/modlock/gamelink"
	"github.com/pkg/errors"
	"github.com/s4wave/spacewave/net/peer"
	"github.com/s4wave/spacewave/net/signaling"
)

// signalingID names the transport's signaling channel, which carries WebRTC
// offers between peers.
const signalingID = "webrtc"

// joinDeadline is how long a join waits at a step before the link opens
// without reaching a step higher than any before it. It covers the
// admission's longest retry (admitRetryMax, 30 s), the signaling socket's
// longest retry (5 s) and one failed attempt at a direct connection (about
// 25 s), so a join that can still succeed reaches the next step first.
const joinDeadline = time.Minute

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

// joinStep derives where a join stands from the admission's state and the
// host's presence.
func joinStep(admission AdmissionState, hostPresent bool) JoinStep {
	switch {
	case admission != AdmissionState_ADMISSION_STATE_ADMITTED:
		return JoinStep_JOIN_STEP_SIGNING_IN
	case !hostPresent:
		return JoinStep_JOIN_STEP_FINDING_HOST
	default:
		return JoinStep_JOIN_STEP_CONNECTING
	}
}

// joinTimeout names why a join that waited deadline at step ended, with what
// the person can do. lastErr is the admission's last failure, and lobby is
// true when the code came from a lobby link, whose host held a relay.
func joinTimeout(step JoinStep, origin, lastErr string, lobby bool) *JoinFailure {
	switch step {
	case JoinStep_JOIN_STEP_SIGNING_IN:
		message := "no answer from " + origin
		if lastErr != "" {
			message += " (" + lastErr + ")"
		}
		return &JoinFailure{Cause: JoinFailureCause_JOIN_FAILURE_CAUSE_NO_SERVICE, Message: message + "; check this PC's internet connection, then join again"}
	case JoinStep_JOIN_STEP_FINDING_HOST:
		return &JoinFailure{
			Cause: JoinFailureCause_JOIN_FAILURE_CAUSE_HOST_ABSENT,
			Message: "no answer from the host's PC at " + origin + "; ask the host to keep " +
				"modlock play --host or --lobby running and to sign in with modlock login, then join again",
		}
	default:
		if lobby {
			return &JoinFailure{
				Cause: JoinFailureCause_JOIN_FAILURE_CAUSE_NO_ROUTE,
				Message: "you reached the host's PC but could not connect to it, even through the lobby's relay; " +
					"check both PCs' internet connections and firewalls, then join again",
			}
		}
		return &JoinFailure{
			Cause: JoinFailureCause_JOIN_FAILURE_CAUSE_NO_ROUTE,
			Message: "you reached the host's PC but could not connect to it directly, as happens behind some routers " +
				"and firewalls; ask the host to open a lobby with modlock play --lobby, then join from its page in " +
				"the Hyperline desktop, or with modlock join and the page's link",
		}
	}
}

// dialed is how a dial of the host ended.
type dialed struct {
	// client is the link's local end.
	client *gamelink.Client
	// err says why no link opened.
	err error
}

// startDial runs dial beside a join's steps. The channel receives how it
// ended, and abandon ends it, closing a link nobody received. The dial's
// context owns the link too, so only a failed join abandons it.
func startDial(ctx context.Context, dial func(context.Context) (*gamelink.Client, error)) (ended <-chan dialed, abandon func()) {
	ctx, cancel := context.WithCancel(ctx)
	result := make(chan dialed, 1)
	go func() {
		defer close(result)
		client, err := dial(ctx)
		result <- dialed{client, err}
	}()
	return result, func() {
		cancel()
		go func() {
			if late := <-result; late.client != nil {
				late.client.Close()
			}
		}()
	}
}

// takeLink returns the link done opened once report has said so, and closes a
// link that report fails to announce.
func takeLink(done dialed, report func(*JoinEvent) error) (*gamelink.Client, error) {
	if done.err != nil {
		return nil, done.err
	}
	if err := report(&JoinEvent{Body: &JoinEvent_Step{Step: JoinStep_JOIN_STEP_LINKED}}); err != nil {
		done.client.Close()
		return nil, err
	}
	return done.client, nil
}

// joinExpired names why a join whose deadline passed ended. A sign-out the
// admission has not acted on yet is still the cause, rather than the step it
// left behind.
func joinExpired(admission *Admission, host *presence, lobby bool) *JoinFailure {
	if err := admission.Usable(); err != nil {
		return &JoinFailure{Cause: JoinFailureCause_JOIN_FAILURE_CAUSE_SIGNED_OUT, Message: err.Error()}
	}
	state, _, lastErr := admission.Snapshot()
	present, _ := host.get()
	return joinTimeout(joinStep(state, present), admission.origin, lastErr, lobby)
}

// awaitLink dials the host with dial and reports each step until the link
// opens, then reports JOIN_STEP_LINKED and returns the link. It ends the join
// with a JoinFailure, reported and returned as the error, as soon as the
// admission stops for want of a sign-in, or once deadline passes without a
// step higher than any before; only before the link opens. A deadline that
// passes while the saved sign-in is unusable names the sign-in as the cause.
// lobby says the code came from a lobby link, for the advice on a timeout.
// Join.tla models this wait.
func awaitLink(
	ctx context.Context,
	admission *Admission,
	host *presence,
	deadline time.Duration,
	lobby bool,
	dial func(context.Context) (*gamelink.Client, error),
	report func(*JoinEvent) error,
) (*gamelink.Client, error) {
	// Dial in the background, so the steps keep reporting meanwhile, and end
	// the dial with any failed join.
	ended, abandon := startDial(ctx, dial)
	linked := false
	defer func() {
		if !linked {
			abandon()
		}
	}()
	fail := func(failure *JoinFailure) (*gamelink.Client, error) {
		_ = report(&JoinEvent{Body: &JoinEvent_Failed{Failed: failure}})
		return nil, errors.New(failure.GetMessage())
	}

	// Report each step, and end the join at the deadline or a sign-out.
	//gostyle:timer deadline
	timer := time.NewTimer(deadline)
	defer timer.Stop()
	var shown, best JoinStep
	for {
		changed := admission.Changed()
		present, moved := host.get()
		if err := admission.Paused(); err != nil {
			return fail(&JoinFailure{Cause: JoinFailureCause_JOIN_FAILURE_CAUSE_SIGNED_OUT, Message: err.Error()})
		}
		state, _, _ := admission.Snapshot()
		if step := joinStep(state, present); step != shown {
			shown = step
			if err := report(&JoinEvent{Body: &JoinEvent_Step{Step: step}}); err != nil {
				return nil, err
			}
			if step > best {
				best = step
				timer.Reset(deadline)
			}
		}
		select {
		case done := <-ended:
			client, err := takeLink(done, report)
			linked = err == nil
			return client, err
		case <-timer.C:
			return fail(joinExpired(admission, host, lobby))
		case <-changed:
		case <-moved:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}
