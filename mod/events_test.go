package mod

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/paralin/modlock/src/wasm"
)

// useRegistry gives the test a mod with no handlers and a host to run it in.
func useRegistry(t *testing.T) {
	t.Helper()
	held := defaultRegistry
	defaultRegistry = Registry{}
	t.Cleanup(func() { defaultRegistry = held })
	useHost(t)
}

// serveEvent sends the mod one event as the host does.
func serveEvent(t *testing.T, method string, event message) {
	t.Helper()
	data, err := event.MarshalVT()
	if err != nil {
		t.Fatal(err)
	}
	if reply := serveMod(registered, &wasm.Call{Method: method, Request: data}); reply.GetError() != "" {
		t.Errorf("%s was refused: %s", method, reply.GetError())
	}
}

// counting returns a function that registers a handler adding one to ran.
func counting[E any](ran *int, register func(handler func(event E))) func() {
	return func() { register(func(E) { *ran++ }) }
}

// TestEventsReachTheirHandlers registers a handler of each event through the
// package's functions and serves the event, which runs the handler at once.
func TestEventsReachTheirHandlers(t *testing.T) {
	ran := 0
	for _, test := range []struct {
		method string
		event  message
		listen func()
	}{
		{"PlayerJoined", &PlayerJoinedEvent{}, counting(&ran, OnPlayerJoin)},
		{"PlayerAway", &PlayerAwayEvent{}, counting(&ran, OnPlayerAway)},
		{"PlayerReturned", &PlayerReturnedEvent{}, counting(&ran, OnPlayerReturn)},
		{"PlayerLeft", &PlayerLeftEvent{}, counting(&ran, OnPlayerLeave)},
		{"PlayersChanged", &PlayersChangedEvent{}, counting(&ran, OnPlayers)},
		{"Damaged", &DamagedEvent{}, counting(&ran, OnDamaged)},
		{"Killed", &KillEvent{}, counting(&ran, OnKill)},
		{"AbilityCast", &AbilityCastEvent{}, counting(&ran, OnAbilityCast)},
		{"Healed", &HealEvent{}, counting(&ran, OnHeal)},
		{"LevelChanged", &LevelEvent{}, counting(&ran, OnLevelChange)},
		{"Melee", &MeleeEvent{}, counting(&ran, OnMelee)},
		{"Parried", &ParryEvent{}, counting(&ran, OnParry)},
		{"Launch", &LaunchEvent{}, counting(&ran, OnLaunch)},
		{"Impact", &ImpactEvent{}, counting(&ran, OnImpact)},
		{"Landed", &LandedEvent{}, counting(&ran, OnLanded)},
	} {
		useRegistry(t)
		ran = 0
		test.listen()
		serveEvent(t, test.method, test.event)
		if ran != 1 {
			t.Errorf("%s ran %d times, want once", test.method, ran)
		}
	}
}

// TestClientEventsWaitForAFrame holds what a client caused until the next
// frame, so a slow handler never spends the client's budget.
func TestClientEventsWaitForAFrame(t *testing.T) {
	ran := 0
	for _, test := range []struct {
		method string
		event  message
		listen func()
	}{
		{"Chat", &ChatEvent{}, counting(&ran, OnChat)},
		{"UiPress", &UiPressEvent{}, counting(&ran, OnUiPress)},
		{"UiInput", &UiInputEvent{}, counting(&ran, OnUiInput)},
		{"UiDocument", &UiDocumentEvent{}, counting(&ran, OnUiDocument)},
		{"UiAction", &UiActionEvent{}, counting(&ran, OnUiAction)},
		{"UiOverlay", &UiOverlayEvent{}, counting(&ran, OnUiOverlay)},
		{"UiPlacement", &UiPlacementEvent{}, counting(&ran, OnUiPlacement)},
		{"UiWindow", &UiWindowEvent{}, counting(&ran, OnUiWindow)},
	} {
		useRegistry(t)
		ran = 0
		test.listen()
		serveEvent(t, test.method, test.event)
		if ran != 0 {
			t.Errorf("%s ran before the frame", test.method)
		}
		serveEvent(t, "Frame", &FrameEvent{})
		serveEvent(t, "Frame", &FrameEvent{})
		if ran != 1 {
			t.Errorf("%s ran %d times, want once", test.method, ran)
		}
	}
}

// TestEventsPassTheirParts hands a handler the parts of its event as the types
// a mod uses, and a modifier event only to the handlers of its name.
func TestEventsPassTheirParts(t *testing.T) {
	// Write down what each handler hears.
	useRegistry(t)
	var heard []string
	hear := func(parts ...any) { heard = append(heard, fmt.Sprintln(parts...)) }
	OnWorld(func(name string) { hear("world", name) })
	OnNpcsRestored(func(err error) { hear("npcs", err) })
	OnInput(func(p Player, pressed, released uint64) {
		hear("input", p.Slot(), pressed == ButtonJump, released == ButtonDash)
	})
	OnRestored(func(p Player, err error) { hear("restored", p.Slot(), err) })
	OnSettingChanged(func(p Player, key, value string) { hear("setting", p.Slot(), key, value) })
	OnPlayerLanguageChanged(func(p Player, language string) { hear("language", p.Slot(), language) })
	OnModifierEvent("STUNNED", func(*ModifierFiredEvent) { hear("stunned") })
	OnModifierEvent("SILENCED", func(*ModifierFiredEvent) { hear("silenced") })

	// Send each once.
	serveEvent(t, "World", &WorldEvent{Map: "dl_midtown"})
	serveEvent(t, "NpcsRestored", &NpcsRestoredEvent{Error: "no such unit"})
	serveEvent(t, "Input", &InputEvent{Player: 2, Pressed: ButtonJump, Released: ButtonDash})
	serveEvent(t, "Restored", &RestoredEvent{Player: 2})
	serveEvent(t, "SettingChanged", &SettingChangedEvent{Player: 2, Key: "hints", Value: "true"})
	serveEvent(t, "PlayerLanguageChanged", &PlayerLanguageChangedEvent{Player: 2, Language: "german"})
	serveEvent(t, "ModifierFired", &ModifierFiredEvent{Name: "STUNNED"})
	want := []string{
		"world dl_midtown\n", "npcs no such unit\n", "input 2 true true\n", "restored 2 <nil>\n",
		"setting 2 hints true\n", "language 2 german\n", "stunned\n",
	}
	if !slices.Equal(heard, want) {
		t.Fatalf("heard %q, want %q", heard, want)
	}
}

// TestServeAnswersEachCall runs the service a call names, and reports a
// service nobody serves, the provider's own error and a call that does not
// decode.
func TestServeAnswersEachCall(t *testing.T) {
	// Serve one service that refuses one method.
	useRegistry(t)
	Serve("arena", func(method string, payload []byte) ([]byte, error) {
		if method == "refuse" {
			return nil, errors.New("not now")
		}
		return append([]byte(method+" "), payload...), nil
	})
	call := func(service, method string) (string, string) {
		data, err := (&ServiceCall{Service: service, Method: method, Payload: []byte("now")}).MarshalVT()
		if err != nil {
			t.Fatal(err)
		}
		reply := serveMod(registered, &wasm.Call{Method: "Serve", Request: data})
		served := &ServiceReply{}
		if err := served.UnmarshalVT(reply.GetResponse()); err != nil {
			t.Fatal(err)
		}
		return string(served.GetPayload()), reply.GetError()
	}

	// Call it each way.
	if payload, refusal := call("arena", "start"); payload != "start now" || refusal != "" {
		t.Errorf("the service answered %q, %q", payload, refusal)
	}
	if _, refusal := call("arena", "refuse"); refusal != "not now" {
		t.Errorf("the provider's error arrived as %q", refusal)
	}
	if _, refusal := call("shop", "start"); refusal != "the mod serves no service shop" {
		t.Errorf("a missing service gave %q", refusal)
	}
	if reply := serveMod(registered, &wasm.Call{Method: "Frame", Request: []byte{0xff}}); reply.GetError() == "" {
		t.Error("an event that does not decode was accepted")
	}
}

// TestRegistryDeliveryTiming checks registration through the default API across
// Start, deferred events, and a frame callback that registers another callback.
