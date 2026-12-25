package output_test

import (
	"testing"

	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/cmd/modlock/internal/output/outputtest"
	"github.com/paralin/modlock/publish"
)

// TestPlaytestDescribesEachEvent prints one line for each kind of event, with
// when and where it happened, and leaves out one with nothing in it.
func TestPlaytestDescribesEachEvent(t *testing.T) {
	load := func(state publish.PlaytestLoadState) *publish.PlaytestEvent_Load {
		return &publish.PlaytestEvent_Load{Load: &publish.PlaytestLoad{State: state, Error: "boom"}}
	}
	for _, test := range []struct {
		event publish.PlaytestEvent
		want  string
	}{
		{publish.PlaytestEvent{}, ""},
		{publish.PlaytestEvent{Body: load(publish.PlaytestLoadState_PLAYTEST_LOAD_STATE_LOADED), LobbyId: "a", Version: "1.0.0"},
			"00:00:01Z [a 1.0.0] the version loaded\n"},
		{publish.PlaytestEvent{Body: load(publish.PlaytestLoadState_PLAYTEST_LOAD_STATE_FAILED), Version: "1.0.0"},
			"00:00:01Z [1.0.0] the version did not load: boom\n"},
		{publish.PlaytestEvent{Body: load(publish.PlaytestLoadState_PLAYTEST_LOAD_STATE_NEXT_GAME)},
			"00:00:01Z the version plays from the next game, because it changes files the players' games have loaded\n"},
		{publish.PlaytestEvent{Body: load(99)},
			"00:00:01Z the version is in a state this modlock does not know; run modlock update\n"},
		{publish.PlaytestEvent{Body: &publish.PlaytestEvent_Problem{Problem: &publish.PlaytestProblem{ProblemId: "p1", Message: "boom"}}},
			"00:00:01Z problem p1: boom\n"},
		{publish.PlaytestEvent{Body: &publish.PlaytestEvent_Problem{Problem: &publish.PlaytestProblem{ProblemId: "p1", Message: "tick", Slow: true}}},
			"00:00:01Z slow problem p1: tick\n"},
		{publish.PlaytestEvent{Body: &publish.PlaytestEvent_Presence{Presence: &publish.PlaytestPresence{SteamId: 7, Name: "Ada", Joined: true}}},
			"00:00:01Z 7 joined (Ada)\n"},
		{publish.PlaytestEvent{Body: &publish.PlaytestEvent_Presence{Presence: &publish.PlaytestPresence{SteamId: 7, Name: "Ada"}}},
			"00:00:01Z 7 left (Ada)\n"},
		{publish.PlaytestEvent{Body: &publish.PlaytestEvent_Lobby{Lobby: &publish.PlaytestLobby{Open: true, GameName: "Arena"}}},
			"00:00:01Z lobby opened: Arena\n"},
		{publish.PlaytestEvent{Body: &publish.PlaytestEvent_Lobby{Lobby: &publish.PlaytestLobby{GameName: "Arena"}}},
			"00:00:01Z lobby closed: Arena\n"},
		{publish.PlaytestEvent{Body: &publish.PlaytestEvent_Missed{Missed: &publish.PlaytestMissed{}}},
			"00:00:01Z some events before this were lost\n"},
		{publish.PlaytestEvent{Body: &publish.PlaytestEvent_Log{Log: &publish.PlaytestLog{Lines: []string{"one", "two"}}}},
			"00:00:01Z log:\n    one\n    two\n"},
	} {
		test.event.AtUnixMillis = 1000
		printed, _ := outputtest.Capture(t, func() (string, error) {
			return "", (&output.Printer{}).Playtest([]*publish.PlaytestEvent{&test.event})
		})
		if printed != test.want {
			t.Errorf("printed %q, want %q", printed, test.want)
		}
	}
}
