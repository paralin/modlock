package roster

import (
	"slices"
	"testing"

	"github.com/paralin/modlock/sandbox/hostcall"
	"github.com/paralin/modlock/src/wasm/players"
)

// TestReport tells an instance of each change to the roster once, naming who
// left before who joined, and tells one that takes no joins only the list.
func TestReport(t *testing.T) {
	// report returns what r tells to, each event with the slots it names.
	type told struct {
		method string
		slots  []int32
	}
	r := New(human)
	report := func(to *Listener, joins bool) []told {
		var events []told
		r.Report(to, joins, func(method string, event hostcall.Message) {
			switch event := event.(type) {
			case *players.PlayersChangedEvent:
				events = append(events, told{method, slotsOf(event.GetPlayers())})
			case *players.PlayerJoinedEvent:
				events = append(events, told{method, []int32{event.GetConnection().GetPlayer()}})
			case *players.PlayerLeftEvent:
				events = append(events, told{method, []int32{event.GetConnection().GetPlayer()}})
			}
		})
		return events
	}
	expect := func(got []told, want ...told) {
		t.Helper()
		if !slices.EqualFunc(got, want, func(a, b told) bool { return a.method == b.method && slices.Equal(a.slots, b.slots) }) {
			t.Fatalf("told %v, want %v", got, want)
		}
	}

	// A new instance hears the human join, once.
	heard := &Listener{}
	expect(report(heard, true), told{"PlayersChanged", []int32{0}}, told{"PlayerJoined", []int32{0}})
	expect(report(heard, true))

	// It hears a bot join, and one that takes its slot replace it.
	bot := &players.BotOptions{Hero: &players.BotOptions_HeroId{HeroId: 4}}
	slot := mustAddBot(t, r, mod, bot)
	expect(report(heard, true), told{"PlayersChanged", []int32{0, slot}}, told{"PlayerJoined", []int32{slot}})
	r.Take(mod)
	mustAddBot(t, r, mod, bot)
	expect(report(heard, true), told{"PlayersChanged", []int32{0, slot}}, told{"PlayerLeft", []int32{slot}}, told{"PlayerJoined", []int32{slot}})

	// An instance that asks for no joins hears only the list.
	expect(report(&Listener{}, false), told{"PlayersChanged", []int32{0, slot}})
}
