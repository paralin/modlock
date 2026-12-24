package peernet

import (
	"context"
	"time"

	"github.com/paralin/modlock/gamelink"
	"github.com/pkg/errors"
)

// joinDeadline is how long a join waits at a step before the link opens
// without reaching a step higher than any before it. It covers the
// admission's longest retry (admitRetryMax, 30 s), the signaling socket's
// longest retry (5 s) and one failed attempt at a direct connection (about
// 25 s), so a join that can still succeed reaches the next step first.
const joinDeadline = time.Minute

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

// joinTimeout names why a join that waited its deadline at step ended, with
// what the person can do. lastErr is the admission's last failure, and lobby is
// true when the code came from a lobby link, whose host held a relay.
func joinTimeout(step JoinStep, origin, lastErr string, lobby bool) *JoinFailure {
	switch {
	case step == JoinStep_JOIN_STEP_SIGNING_IN:
		message := "no answer from " + origin
		if lastErr != "" {
			message += " (" + lastErr + ")"
		}
		return &JoinFailure{Cause: JoinFailureCause_JOIN_FAILURE_CAUSE_NO_SERVICE, Message: message + "; check this PC's internet connection, then join again"}
	case step == JoinStep_JOIN_STEP_FINDING_HOST:
		return &JoinFailure{Cause: JoinFailureCause_JOIN_FAILURE_CAUSE_HOST_ABSENT, Message: "no answer from the host's PC at " + origin +
			"; ask the host to keep modlock play --host or --lobby running and to sign in with modlock login, then join again"}
	case lobby:
		return &JoinFailure{Cause: JoinFailureCause_JOIN_FAILURE_CAUSE_NO_ROUTE, Message: "you reached the host's PC but could not connect to it, " +
			"even through the lobby's relay; check both PCs' internet connections and firewalls, then join again"}
	default:
		return &JoinFailure{Cause: JoinFailureCause_JOIN_FAILURE_CAUSE_NO_ROUTE, Message: "you reached the host's PC but could not connect to it directly, " +
			"as happens behind some routers and firewalls; ask the host to open a lobby with modlock play --lobby, " +
			"then join from its page in the Hyperline desktop, or with modlock join and the page's link"}
	}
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
	// Dial in the background, so the steps keep reporting meanwhile. The
	// dial's context owns the link it returns, so only a failed join ends it.
	dialCtx, cancelDial := context.WithCancel(ctx)
	type dialed struct {
		client *gamelink.Client
		err    error
	}
	result := make(chan dialed, 1)
	go func() {
		client, err := dial(dialCtx)
		result <- dialed{client, err}
	}()
	fail := func(failure *JoinFailure) (*gamelink.Client, error) {
		cancelDial()
		go func() {
			if late := <-result; late.client != nil {
				late.client.Close()
			}
		}()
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
				cancelDial()
				return nil, err
			}
			if step > best {
				best = step
				timer.Reset(deadline)
			}
		}
		select {
		case done := <-result:
			if done.err != nil {
				cancelDial()
				return nil, done.err
			}
			if err := report(&JoinEvent{Body: &JoinEvent_Step{Step: JoinStep_JOIN_STEP_LINKED}}); err != nil {
				done.client.Close()
				cancelDial()
				return nil, err
			}
			return done.client, nil
		case <-timer.C:
			// A sign-out the admission has not acted on yet is still the
			// cause, rather than the step it left behind.
			if err := admission.Usable(); err != nil {
				return fail(&JoinFailure{Cause: JoinFailureCause_JOIN_FAILURE_CAUSE_SIGNED_OUT, Message: err.Error()})
			}
			state, _, lastErr := admission.Snapshot()
			present, _ := host.get()
			return fail(joinTimeout(joinStep(state, present), admission.origin, lastErr, lobby))
		case <-changed:
		case <-moved:
		case <-ctx.Done():
			cancelDial()
			return nil, ctx.Err()
		}
	}
}
