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
func TestRegistryDeliveryTiming(t *testing.T) {
	// Isolate the module's default callbacks and game clock.
	useRegistry(t)
	var runs []string
	record := func(name string) { runs = append(runs, name) }
	OnStart(func([]string) {
		record("start")
		OnDamage(func(*DamageEvent) *DamageResult { return nil })
		OnStart(func([]string) { record("late-start") })
	})
	OnFrame(func(*FrameEvent) {
		record("frame")
		OnFrame(func(*FrameEvent) { record("late-frame") })
	})

	// Start's range keeps its initial length; its subscription sees new handlers.
	result, err := registered.Start(&StartEvent{})
	if err != nil || !result.GetDamage() || !slices.Equal(runs, []string{"start"}) {
		t.Fatalf("start: %v, %v, %v", result, err, runs)
	}
	Command("hello", func(p Player, args string) {
		if p != PlayerOf(2) || args != "world" {
			t.Fatalf("command: %v %q", p, args)
		}
		record("command")
	})
	OnChat(func(*ChatEvent) { record("chat") })
	OnUiPress(func(*UiPressEvent) { record("press") })

	// Command keeps the old named handler; chat and UI see late registrations.
	claim, err := registered.Command(&CommandEvent{Player: 2, Line: " hello  world "})
	if err != nil || !claim.GetClaimed() {
		t.Fatalf("claim: %v, %v", claim, err)
	}
	_ = registered.Chat(&ChatEvent{})
	_ = registered.UiPress(&UiPressEvent{})
	Command("hello", func(Player, string) { record("replacement") })
	OnChat(func(*ChatEvent) { record("late-chat") })
	OnUiPress(func(*UiPressEvent) { record("late-press") })
	if !slices.Equal(runs, []string{"start"}) {
		t.Fatalf("ran before frame: %v", runs)
	}

	// Timers run first, and a frame range excludes its own late registration.
	_ = registered.Frame(&FrameEvent{})
	want := []string{"start", "command", "chat", "late-chat", "press", "late-press", "frame"}
	if !slices.Equal(runs, want) {
		t.Fatalf("first frame: %v", runs)
	}
	runs = nil
	_ = registered.Frame(&FrameEvent{})
	if !slices.Equal(runs, []string{"frame", "late-frame"}) {
		t.Fatalf("second frame: %v", runs)
	}
}

// TestRegistryLateHandlers checks which events a started mod never receives.
func TestRegistryLateHandlers(t *testing.T) {
	// Ask for damage, leaves and spawns, one of them from a start handler.
	r := &Registry{}
	r.OnDamage(func(*DamageEvent) *DamageResult { return nil })
	r.OnSpawn(func(Player, *Pawn) {})
	r.OnStart(func([]string) {
		if r.playerEvents.misses((*StartResult).GetJoins) {
			t.Error("missed joins before the start ended")
		}
		r.OnPlayerLeave(func(*PlayerLeftEvent) {})
	})
	if _, err := r.Start(&StartEvent{}); err != nil {
		t.Fatal(err)
	}

	// Leaves bring joins too, and spawns their modifier event.
	for name, missed := range map[string]struct{ got, want bool }{
		"damage":  {r.combatEvents.misses((*StartResult).GetDamage), false},
		"joins":   {r.playerEvents.misses((*StartResult).GetJoins), false},
		"spawns":  {r.playerEvents.misses(wantsModifier(respawnedEvent)), false},
		"parries": {r.combatEvents.misses((*StartResult).GetParries), true},
		"chat":    {r.misses((*StartResult).GetChat), true},
		"killed":  {r.combatEvents.misses(wantsModifier("KILLED")), true},
	} {
		if missed.got != missed.want {
			t.Errorf("%s: missed %v, want %v", name, missed.got, missed.want)
		}
	}
}

// TestRegistryFolds checks how the answers of an event's handlers combine: the
// last service of a name serves, a hit's amount passes from handler to handler,
// and a ping's mutes join.
func TestRegistryFolds(t *testing.T) {
	// A zero Registry accepts named replacements and reports missing services.
	var registry Registry
	registry.RegisterService("echo", func(string, []byte) ([]byte, error) { return []byte("old"), nil })
	registry.RegisterService("echo", func(string, []byte) ([]byte, error) { return []byte("new"), nil })
	reply, err := registry.Serve(&ServiceCall{Service: "echo"})
	if err != nil || string(reply.GetPayload()) != "new" {
		t.Fatalf("service: %v, %v", reply, err)
	}
	if _, err := registry.Serve(&ServiceCall{Service: "missing"}); err == nil {
		t.Fatal("missing service accepted")
	}

	// Damage carries amounts forward and stops at the first block.
	amount := float32(7)
	registry.OnDamage(func(*DamageEvent) *DamageResult { return &DamageResult{Amount: &amount} })
	registry.OnDamage(func(hit *DamageEvent) *DamageResult {
		if hit.GetAmount() != amount {
			t.Fatalf("damage amount: %v", hit)
		}
		blocked := true
		return &DamageResult{Block: &blocked}
	})
	registry.OnDamage(func(*DamageEvent) *DamageResult { t.Fatal("ran after block"); return nil })
	damage, err := registry.Damage(&DamageEvent{})
	if err != nil || !damage.GetBlock() {
		t.Fatalf("damage: %v, %v", damage, err)
	}

	// Ping combines slots without duplicates while preserving first occurrence.
	registry.OnPing(func(*PingEvent) *PingResult { return &PingResult{MuteVoice: []int32{2, 1}} })
	registry.OnPing(func(*PingEvent) *PingResult { return &PingResult{MuteVoice: []int32{1, 3}} })
	ping, err := registry.Ping(&PingEvent{})
	if err != nil || !slices.Equal(ping.GetMuteVoice(), []int32{2, 1, 3}) {
		t.Fatalf("ping: %v, %v", ping, err)
	}
}

// TestServiceCallsEndOnce completes a started call once, in a later frame when
// the host refused to start it.
func TestServiceCallsEndOnce(t *testing.T) {
	// A refused host start still completes after CallServiceLater returns.
	resetClock(t)
	refused := 0
	var refusedError error
	CallServiceLater("missing", "method", nil, 0, func(_ []byte, err error) {
		refused++
		refusedError = err
	})
	if refused != 0 {
		t.Fatal("refused call completed before returning")
	}
	frame(0)
	if refused != 1 || refusedError == nil {
		t.Fatalf("refused call: %d, %v", refused, refusedError)
	}

	// A seeded successful host call is removed before its callback can reenter.
	completions := 0
	event := &ServiceRepliedEvent{Call: 9, Payload: []byte("answer")}
	var pending serviceCalls
	pending.add(9, func(reply []byte, err error) {
		completions++
		if err != nil || string(reply) != "answer" {
			t.Fatalf("completion: %q, %v", reply, err)
		}
		_ = pending.ServiceReplied(event)
	})
	_ = pending.ServiceReplied(event)
	_ = pending.ServiceReplied(event)
	if completions != 1 {
		t.Fatalf("completed %d times", completions)
	}
}

// TestConvarQueriesEndOnce ends a started query once, in a later frame when the
// host could not start it, and reads only a plain hero identifier.
func TestConvarQueriesEndOnce(t *testing.T) {
	// A console variable query the host cannot start ends unavailable after
	// QueryConvarLater returns, and PreferredHeroLater then gives no hero.
	resetClock(t)
	var misses []ConvarMiss
	PlayerOf(1).QueryConvarLater(HideoutHeroConvar, 0, func(_ string, miss ConvarMiss) { misses = append(misses, miss) })
	heroes := 0
	PlayerOf(1).PreferredHeroLater(0, func(_ uint32, ok bool) {
		heroes++
		if ok {
			t.Fatal("unstarted query gave a hero")
		}
	})
	if len(misses) != 0 || heroes != 0 {
		t.Fatal("unstarted query ended before returning")
	}
	frame(0)
	if !slices.Equal(misses, []ConvarMiss{ConvarMissUnavailable}) || heroes != 1 {
		t.Fatalf("unstarted query: %v, %d", misses, heroes)
	}

	// An answered query ends once, even when its end reenters with the same
	// event, and only a plain positive decimal counts as a hero.
	var queries convarQueries
	answer := &ConvarAnsweredEvent{Query: 4, Value: "15"}
	queries.add(4, func(value string, miss ConvarMiss) {
		misses = append(misses, miss)
		_ = queries.ConvarAnswered(answer)
	})
	_ = queries.ConvarAnswered(answer)
	_ = queries.ConvarAnswered(&ConvarAnsweredEvent{Query: 4, Miss: ConvarMissTimeout})
	if !slices.Equal(misses, []ConvarMiss{ConvarMissUnavailable, ConvarMissNone}) {
		t.Fatalf("answered query: %v", misses)
	}
	for value, want := range map[string]uint32{"15": 15, "0": 0, "015": 0, "+3": 0, "-1": 0, "4294967296": 0, "4294967295": 4294967295} {
		if hero, _ := hideoutHero(value); hero != want {
			t.Errorf("hideoutHero(%q) = %d, want %d", value, hero, want)
		}
	}
}
