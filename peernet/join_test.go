package peernet

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/paralin/modlock/gamelink"
	"github.com/s4wave/spacewave/net/crypto"
)

// fixedSignIn is a saved sign-in that never changes.
type fixedSignIn SignIn

// Read returns the sign-in.
func (f fixedSignIn) Read() SignIn { return SignIn(f) }

// Watch waits for ctx, since the sign-in never changes.
func (f fixedSignIn) Watch(ctx context.Context, changed func()) error {
	<-ctx.Done()
	return nil
}

// TestAwaitLinkEndsWithItsCause holds a join where it stands and checks that
// it ends at the deadline with the cause of the step it waited at, at once on
// a sign-out, and with the link once the dial opens it. Progress to a higher
// step restarts the deadline.
func TestAwaitLinkEndsWithItsCause(t *testing.T) {
	const deadline = 300 * time.Millisecond
	signedIn := fixedSignIn{Token: "good", Account: "creator"}
	for _, tc := range []struct {
		name    string
		signIn  fixedSignIn
		state   AdmissionState
		present bool
		// arrive makes the host present this long after the start, if set.
		arrive time.Duration
		// links makes the dial open the link this long after the start.
		links time.Duration
		// lobby says the code came from a lobby link.
		lobby bool
		steps []JoinStep
		cause JoinFailureCause
		// least is the shortest time the join may take.
		least time.Duration
		// advice is text the failure's message holds, if set.
		advice string
	}{
		{name: "service never admits", signIn: signedIn, state: AdmissionState_ADMISSION_STATE_CONNECTING, steps: []JoinStep{JoinStep_JOIN_STEP_SIGNING_IN}, cause: JoinFailureCause_JOIN_FAILURE_CAUSE_NO_SERVICE, least: deadline},
		{name: "host never answers", signIn: signedIn, state: AdmissionState_ADMISSION_STATE_ADMITTED, steps: []JoinStep{JoinStep_JOIN_STEP_FINDING_HOST}, cause: JoinFailureCause_JOIN_FAILURE_CAUSE_HOST_ABSENT, least: deadline},
		{name: "no direct route", signIn: signedIn, state: AdmissionState_ADMISSION_STATE_ADMITTED, present: true, steps: []JoinStep{JoinStep_JOIN_STEP_CONNECTING}, cause: JoinFailureCause_JOIN_FAILURE_CAUSE_NO_ROUTE, least: deadline, advice: "modlock play --lobby"},
		{name: "no route through the lobby's relay", signIn: signedIn, state: AdmissionState_ADMISSION_STATE_ADMITTED, present: true, lobby: true, steps: []JoinStep{JoinStep_JOIN_STEP_CONNECTING}, cause: JoinFailureCause_JOIN_FAILURE_CAUSE_NO_ROUTE, least: deadline, advice: "even through the lobby's relay"},
		{name: "host answers late", signIn: signedIn, state: AdmissionState_ADMISSION_STATE_ADMITTED, arrive: 200 * time.Millisecond, steps: []JoinStep{JoinStep_JOIN_STEP_FINDING_HOST, JoinStep_JOIN_STEP_CONNECTING}, cause: JoinFailureCause_JOIN_FAILURE_CAUSE_NO_ROUTE, least: 200*time.Millisecond + deadline},
		{name: "signed out", state: AdmissionState_ADMISSION_STATE_SIGNED_OUT, cause: JoinFailureCause_JOIN_FAILURE_CAUSE_SIGNED_OUT},
		{name: "signed out before the admission saw it", state: AdmissionState_ADMISSION_STATE_ADMITTED, steps: []JoinStep{JoinStep_JOIN_STEP_FINDING_HOST}, cause: JoinFailureCause_JOIN_FAILURE_CAUSE_SIGNED_OUT, least: deadline},
		{name: "links", signIn: signedIn, state: AdmissionState_ADMISSION_STATE_ADMITTED, present: true, links: 50 * time.Millisecond, steps: []JoinStep{JoinStep_JOIN_STEP_CONNECTING, JoinStep_JOIN_STEP_LINKED}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Hold the admission and the host's presence where the case
			// puts them.
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			key, _, err := crypto.GenerateEd25519Key(nil)
			if err != nil {
				t.Fatal(err)
			}

			// Set the admission and the host where the case starts.
			admission := NewAdmission("https://service.test", key, tc.signIn)
			admission.set(tc.state, SignIn(tc.signIn), "")
			host := newPresence()
			host.set(tc.present)
			if tc.arrive != 0 {
				time.AfterFunc(tc.arrive, func() { host.set(true) })
			}

			// Dial a host that opens the link only when the case says so.
			dialEnded := make(chan struct{})
			dial := func(ctx context.Context) (*gamelink.Client, error) {
				// Open the link at the case's time, or wait for the end.
				defer close(dialEnded)
				if tc.links != 0 {
					select {
					case <-time.After(tc.links):
						return nil, nil
					case <-ctx.Done():
					}
				}
				<-ctx.Done()
				return nil, ctx.Err()
			}

			// Record each step and the failure, which ends the reports.
			var mtx sync.Mutex
			var steps []JoinStep
			var failure *JoinFailure
			report := func(event *JoinEvent) error {
				// Refuse a report after the failure, which ends them.
				mtx.Lock()
				defer mtx.Unlock()
				if failure != nil {
					t.Error("reported after the failure:", event)
				}
				switch body := event.GetBody().(type) {
				case *JoinEvent_Step:
					steps = append(steps, body.Step)
				case *JoinEvent_Failed:
					failure = body.Failed
				}
				return nil
			}

			// Wait, and check how the join ended.
			start := time.Now()
			_, err = awaitLink(ctx, admission, host, deadline, tc.lobby, dial, report)
			took := time.Since(start)

			// Check the steps, then the cause and when it came.
			mtx.Lock()
			defer mtx.Unlock()
			if !slices.Equal(steps, tc.steps) {
				t.Errorf("steps %v, want %v", steps, tc.steps)
			}
			if tc.cause == JoinFailureCause_JOIN_FAILURE_CAUSE_UNSPECIFIED {
				if err != nil || failure != nil {
					t.Fatalf("join failed: %v %v", err, failure)
				}
				return
			}
			if failure.GetCause() != tc.cause || err == nil || err.Error() != failure.GetMessage() {
				t.Fatalf("ended with %v (%v), want %v", failure, err, tc.cause)
			}
			if !strings.Contains(failure.GetMessage(), tc.advice) {
				t.Errorf("message %q, want it to hold %q", failure.GetMessage(), tc.advice)
			}
			if took < tc.least || took > tc.least+2*time.Second {
				t.Errorf("ended after %v, want %v", took, tc.least)
			}
			select {
			case <-dialEnded:
			case <-ctx.Done():
				t.Fatal("the failed join left its dial running")
			}
		})
	}
}
