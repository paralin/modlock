package server

import (
	"path/filepath"
	"testing"

	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/src/host_app/control"
	scorespb "github.com/paralin/modlock/src/wasm/scores"
)

// TestLocalScores ranks the scores of a mod that declares boards on this
// computer: a report posts an entry, and a read returns it under its player's
// name.
func TestLocalScores(t *testing.T) {
	// The fixtures send the scores calls here.
	_, build := writeProject(t, `{"slug":"trial","boards":[{"name":"trial.time","unit":"UNIT_MILLISECONDS",`+
		`"order":"ORDER_ASCENDING","keep":"KEEP_BEST"}]}`)
	out := &output.Printer{Brief: true}
	scores, err := newLocalScores(out, []string{build}, "")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "local.pb")
	if _, err := writeFixtures(out, []string{build}, path, "", &localPersist{}, scores); err != nil {
		t.Fatal(err)
	}
	forwards := readFixtures(t, path).GetForwards()
	if len(forwards) != 1 || forwards[0].GetService() != "scores" || forwards[0].GetTarget() != "this computer" {
		t.Fatalf("forwards %v, want scores to this computer", forwards)
	}

	// A player reports a time.
	scores.follow(func(*control.HostEvent) {})(&control.HostEvent{Body: &control.HostEvent_Joined{
		Joined: &control.PlayerJoined{Slot: 0, Name: "Pilot", SteamId: 7, Generation: 1},
	}})
	answer := scores.answer(refuseCall)
	me := &scorespb.ScoreConnection{Slot: 0, SteamId: 7, Generation: 1, Proof: "bound"}
	report, _ := (&scorespb.ScoreReport{Board: "trial.time", Player: 0, Value: 41250, Connection: me}).MarshalVT()
	if _, err := answer(t.Context(), &control.ServiceCall{Mod: "trial", Service: "scores", Method: "Report", Payload: report}); err != nil {
		t.Fatal(err)
	}

	// The board holds it.
	query, _ := (&scorespb.BoardQuery{Board: "trial.time"}).MarshalVT()
	reply, err := answer(t.Context(), &control.ServiceCall{Mod: "trial", Service: "scores", Method: "Read", Payload: query})
	if err != nil {
		t.Fatal(err)
	}
	page := &scorespb.BoardPage{}
	if err := page.UnmarshalVT(reply); err != nil {
		t.Fatal(err)
	}
	if rows := page.GetRows(); len(rows) != 1 || rows[0].GetValue() != 41250 || rows[0].GetName() != "Pilot" {
		t.Fatalf("read %v, want Pilot's 41250", rows)
	}

	// Another service is not answered here.
	if _, err := answer(t.Context(), &control.ServiceCall{Mod: "trial", Service: "other"}); err == nil {
		t.Fatal("another service was answered with no forward")
	}
}
