package provide

import (
	"slices"
	"testing"

	"github.com/paralin/modlock/src/wasm"
	"github.com/paralin/modlock/src/wasm/persist"
	"github.com/paralin/modlock/src/wasm/scores"
)

// TestServices checks who answers each service of a mod, in the game, with an
// origin to forward to, and in the sandbox.
func TestServices(t *testing.T) {
	// Name three services, one of which has a fixture, and declare a board and
	// a record type in turn.
	named := []*wasm.Service{{Name: "scores"}, {Name: "drills"}, {Name: "news", Optional: true}}
	board := []*scores.Board{{}}
	record := []*persist.RecordType{{}}
	fixture := func(service string) (bool, error) { return service == "drills", nil }
	game := Available{Fixture: fixture}
	forwarded := Available{Fixture: fixture, Forwarded: true}
	sandbox := Available{Fixture: fixture, Scores: true}

	// Compare the providers of each.
	for name, c := range map[string]struct {
		manifest  *wasm.Manifest
		available Available
		want      []Service
	}{
		"game": {&wasm.Manifest{Services: named}, game, []Service{
			{"scores", Nobody, true, false}, {"drills", Fixture, true, false}, {"news", Nobody, true, true},
		}},
		"game with boards": {&wasm.Manifest{Services: named, Boards: board}, game, []Service{
			{"scores", Here, true, false}, {"drills", Fixture, true, false}, {"news", Nobody, true, true},
		}},
		"declared only": {&wasm.Manifest{Boards: board, Persist: record}, game, []Service{
			{"persist", Here, false, false}, {"scores", Here, false, false},
		}},
		"forwarded": {&wasm.Manifest{Services: named, Boards: board, Persist: record}, forwarded, []Service{
			{"persist", Here, false, false}, {"scores", Forward, true, false}, {"drills", Forward, true, false}, {"news", Forward, true, true},
		}},
		"sandbox without boards": {&wasm.Manifest{Services: named}, sandbox, []Service{
			{"scores", Here, true, false}, {"drills", Fixture, true, false}, {"news", Nobody, true, true},
		}},
		"sandbox with nothing named": {&wasm.Manifest{}, sandbox, []Service{{"scores", Here, false, false}}},
	} {
		got, err := Services(c.manifest, c.available)
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, %v, want %v", name, got, err, c.want)
		}
	}
}
