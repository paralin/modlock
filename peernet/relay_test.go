package peernet

import (
	"testing"

	"github.com/s4wave/spacewave/net/crypto"
	"time"

	"github.com/aperturerobotics/controllerbus/directive"
	"github.com/paralin/modlock/publish"
	"github.com/s4wave/spacewave/net/peer"
	"github.com/s4wave/spacewave/net/transport/webrtc"
)

// asked is a directive a controller is asked to resolve.
type asked struct {
	directive.Instance
	// directive is what was asked.
	directive directive.Directive
}

// GetDirective returns what was asked.
func (a asked) GetDirective() directive.Directive { return a.directive }

// TestRelayServers keeps the TURN addresses of the servers with a credential,
// while their credentials last a minute more.
func TestRelayServers(t *testing.T) {
	now := time.UnixMilli(1_000_000)
	servers := []*publish.RelayServer{
		{Urls: []string{"stun:a.test", "turn:a.test", "turns:a.test"}, Username: "user", Credential: "secret"},
		{Urls: []string{"stun:b.test"}, Username: "user", Credential: "secret"},
		{Urls: []string{"turn:c.test"}, Username: "user"},
		{Urls: []string{"turn:d.test"}, Credential: "secret"},
	}

	// Only the first server can relay.
	fresh := &publish.Relay{Servers: servers, ExpiresAt: now.Add(time.Minute).UnixMilli() + 1}
	kept := relayServers(fresh, now)
	want := &webrtc.IceServerConfig{
		Urls: []string{"turn:a.test", "turns:a.test"}, Username: "user", Credential: &webrtc.IceServerConfig_Password{Password: "secret"},
	}
	if len(kept) != 1 || !kept[0].EqualVT(want) {
		t.Errorf("kept %v, want %v", kept, want)
	}

	// A relay about to expire is as good as none.
	for name, relay := range map[string]*publish.Relay{"no relay": nil, "expiring": {Servers: servers, ExpiresAt: now.Add(time.Minute).UnixMilli()}} {
		if kept := relayServers(relay, now); kept != nil {
			t.Errorf("%s: kept %v", name, kept)
		}
	}
}

// TestRelayOffersDirectFirst offers the direct path alone until a lobby holds
// a relay, and again once it lets go.
func TestRelayOffersDirectFirst(t *testing.T) {
	relay := NewRelay(newPeer(t))
	held := &publish.Relay{
		Servers:   []*publish.RelayServer{{Urls: []string{"turn:a.test"}, Username: "user", Credential: "secret"}},
		ExpiresAt: time.Now().Add(time.Hour).UnixMilli(),
	}
	for _, step := range []struct {
		hold *publish.Relay
		want []string
	}{{nil, []string{directServer}}, {held, []string{directServer, "turn:a.test"}}, {nil, []string{directServer}}} {
		relay.Hold(step.hold)
		config, err := relay.ICEConfig(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(config.GetIceServers()) != len(step.want) {
			t.Fatalf("offered %v, want %v", config, step.want)
		}
		for i, server := range config.GetIceServers() {
			if server.GetUrls()[0] != step.want[i] {
				t.Errorf("server %d is %v, want %s", i, server, step.want[i])
			}
		}
	}
}

// TestRelayAnswersItsPeer supplies its servers to the links of its own peer and
// to no other.
func TestRelayAnswersItsPeer(t *testing.T) {
	local := newPeer(t)
	relay := NewRelay(local)
	for id, want := range map[peer.ID]int{local: 1, newPeer(t): 0} {
		resolvers, err := relay.HandleDirective(t.Context(), asked{directive: webrtc.NewLookupICEProvider(id)})
		if err != nil || len(resolvers) != want {
			t.Errorf("gave %d resolvers, %v; want %d", len(resolvers), err, want)
		}
	}
}

func newPeer(t *testing.T) peer.ID {
	t.Helper()
	key, _, err := crypto.GenerateEd25519Key(nil)
	if err != nil {
		t.Fatal(err)
	}
	id, err := peer.IDFromPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return id
}
