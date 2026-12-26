package peernet

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aperturerobotics/starpc/srpc"
	"github.com/pkg/errors"
	"github.com/s4wave/spacewave/net/crypto"
)

// hostCall is a call of Host that sends inputs and then ends.
type hostCall struct {
	srpc.Stream
	// ctx is the call's context.
	ctx context.Context
	// inputs are what the caller still sends.
	inputs []*HostInput
}

// Context returns the call's context.
func (c *hostCall) Context() context.Context { return c.ctx }

// Send refuses every event, since no test here gets that far.
func (c *hostCall) Send(*HostEvent) error { return errors.New("an event was sent") }

// SendAndClose refuses every event.
func (c *hostCall) SendAndClose(event *HostEvent) error { return c.Send(event) }

// Recv returns the next input.
func (c *hostCall) Recv() (*HostInput, error) {
	if len(c.inputs) == 0 {
		return nil, errors.New("the caller left")
	}
	input := c.inputs[0]
	c.inputs = c.inputs[1:]
	return input, nil
}

// RecvTo is not used.
func (c *hostCall) RecvTo(*HostInput) error { return errors.New("not used") }

// joinCall is a call of Join.
type joinCall struct {
	SRPCPeerNet_JoinStream
	// ctx is the call's context.
	ctx context.Context
}

// Context returns the call's context.
func (c *joinCall) Context() context.Context { return c.ctx }

// TestCallsCheckTheirRequest refuses a request that names nothing to reach
// before waiting for the peer, which never runs here.
func TestCallsCheckTheirRequest(t *testing.T) {
	service := NewService("https://service.test", "", fixedSignIn{})
	host := func(inputs ...*HostInput) error {
		return service.Host(&hostCall{ctx: t.Context(), inputs: inputs})
	}
	start := func(port uint32) *HostInput {
		return &HostInput{Body: &HostInput_Start{Start: &HostRequest{Port: port}}}
	}
	_, probe := service.Probe(t.Context(), &ProbeRequest{PeerId: "0OIl"})
	for want, err := range map[string]error{
		"the caller left":             host(),
		"name the game server's port": host(start(0)),
		"the game server's port":      host(start(65536)),
		"name the game server's":      host(&HostInput{}),
		"a join code is":              service.Join(&JoinRequest{Code: "code"}, &joinCall{ctx: t.Context()}),
		"read the peer ID":            probe,
	} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("got %v, want %q", err, want)
		}
	}
}

// TestCallsNeedASignIn names the missing sign-in of a peer that runs, and
// waits for one that does not only until the call ends.
func TestCallsNeedASignIn(t *testing.T) {
	// Before the peer runs, a call ends with its context.
	service := NewService("https://service.test", "", fixedSignIn{})
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	remote := newPeer(t)
	if _, err := service.Probe(ended, &ProbeRequest{PeerId: remote.String()}); !errors.Is(err, context.Canceled) {
		t.Errorf("the probe ended with %v", err)
	}
	if _, err := service.GetPeer(ended, &GetPeerRequest{}); !errors.Is(err, context.Canceled) {
		t.Errorf("reading the peer ended with %v", err)
	}

	// Run the peer without a sign-in.
	key, _, err := crypto.GenerateEd25519Key(nil)
	if err != nil {
		t.Fatal(err)
	}
	service.admission = NewAdmission(service.origin, key, service.signIn)
	close(service.ready)
	_, probe := service.Probe(t.Context(), &ProbeRequest{PeerId: remote.String()})
	for name, err := range map[string]error{
		"probe": probe,
		"host":  service.Host(&hostCall{ctx: t.Context(), inputs: []*HostInput{{Body: &HostInput_Start{Start: &HostRequest{Port: 27015}}}}}),
		"join":  service.Join(&JoinRequest{Code: (JoinCode{Host: remote, Session: 1}).String()}, &joinCall{ctx: t.Context()}),
	} {
		if err == nil || !strings.Contains(err.Error(), "not signed in to https://service.test") {
			t.Errorf("%s: got %v", name, err)
		}
	}
	if service.hosting.Load() {
		t.Error("a refused call holds the daemon's one session")
	}
}

// TestSavedSignInMissing reads a file that is not there as signed out.
func TestSavedSignInMissing(t *testing.T) {
	saved := SavedSignIn{Path: filepath.Join(t.TempDir(), "session.json"), Origin: "https://service.test"}
	if got := saved.Read(); got != (SignIn{}) {
		t.Errorf("read %v", got)
	}
}
