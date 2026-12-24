package server

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/cmd/modlock/internal/output/outputtest"
	"github.com/paralin/modlock/src/host_app/control"
	scorespb "github.com/paralin/modlock/src/wasm/scores"
)

// TestWriteFixtures checks a real-game session hands the host its project's
// fixtures and names who answers each service.
func TestWriteFixtures(t *testing.T) {
	// A project names a needed service with a fixture, an optional one
	// without, and a needed one without.
	dir := t.TempDir()
	build := filepath.Join(dir, "build")
	manifest := `{"slug":"drills","services":[{"name":"example.drills.v1"},` +
		`{"name":"example.ghosts.v1","optional":true},{"name":"example.scores.v1"}]}`
	for _, file := range []string{filepath.Join(dir, "mod.json"), filepath.Join(build, "mod.json")} {
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fixture := filepath.Join(dir, "services", "example.drills.v1.json")
	if err := os.MkdirAll(filepath.Dir(fixture), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fixture, []byte(`{"read": { "key": "slide" }, "save": true}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// Write the host's file, keeping what the session prints.
	path := filepath.Join(t.TempDir(), "fixtures.pb")
	printed, written := outputtest.Capture(t, func() (string, error) {
		return writeFixtures(&output.Printer{}, []string{build}, path, "", &localPersist{}, &localScores{})
	})
	if written != path {
		t.Fatalf("wrote %q, want %q", written, path)
	}

	// Each service names its provider, and the missing needed one says how to
	// add it.
	for _, want := range []string{
		"drills: service example.drills.v1: fixture " + fixture,
		"drills: service example.ghosts.v1: nobody (optional)",
		"drills: service example.scores.v1: nobody; the mod needs it, so add " +
			filepath.Join("services", "example.scores.v1.json"),
	} {
		if !strings.Contains(printed, want) {
			t.Errorf("output lacks %q:\n%s", want, printed)
		}
	}

	// The file holds each method's compact reply, in method order.
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	fixtures := &control.Fixtures{}
	if err := fixtures.UnmarshalVT(data); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, each := range fixtures.GetFixtures() {
		got = append(got, each.GetMod()+" "+each.GetService()+" "+each.GetMethod()+" "+
			string(each.GetPayload())+" "+each.GetSource())
	}
	want := []string{
		"drills example.drills.v1 read {\"key\":\"slide\"} " + fixture,
		"drills example.drills.v1 save true " + fixture,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("fixtures:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// A built mod outside a project, with no fixture, writes no file.
	none, err := writeFixtures(&output.Printer{Brief: true}, []string{dir}, filepath.Join(t.TempDir(), "none.pb"), "", &localPersist{}, &localScores{})
	if err != nil || none != "" {
		t.Fatalf("a mod without fixtures wrote %q, %v", none, err)
	}

	// A forward origin forwards every service the mod names, fixture or not.
	forwarded := filepath.Join(t.TempDir(), "forwarded.pb")
	printed, _ = outputtest.Capture(t, func() (string, error) {
		return writeFixtures(&output.Printer{}, []string{build}, forwarded, "http://127.0.0.1:9", &localPersist{}, &localScores{})
	})
	data, err = os.ReadFile(forwarded)
	if err != nil {
		t.Fatal(err)
	}
	fixtures = &control.Fixtures{}
	if err := fixtures.UnmarshalVT(data); err != nil {
		t.Fatal(err)
	}
	got = nil
	for _, each := range fixtures.GetForwards() {
		got = append(got, each.GetMod()+" "+each.GetService()+" "+each.GetTarget())
		if !strings.Contains(printed, "drills: service "+each.GetService()+": forwarded to http://127.0.0.1:9") {
			t.Errorf("output lacks the forward of %s:\n%s", each.GetService(), printed)
		}
	}
	if len(fixtures.GetFixtures()) != 0 || !slices.Equal(got, []string{
		"drills example.drills.v1 http://127.0.0.1:9",
		"drills example.ghosts.v1 http://127.0.0.1:9",
		"drills example.scores.v1 http://127.0.0.1:9",
	}) {
		t.Errorf("forwarded %q with %d fixtures", got, len(fixtures.GetFixtures()))
	}

	// A mod that declares boards has its scores ranked on this computer: a
	// report posts an entry, and a read returns it under its player's name.
	ranked := filepath.Join(t.TempDir(), "build")
	if err := os.MkdirAll(ranked, 0o755); err != nil {
		t.Fatal(err)
	}
	boardsManifest := `{"slug":"trial","boards":[{"name":"trial.time","unit":"UNIT_MILLISECONDS",` +
		`"order":"ORDER_ASCENDING","keep":"KEEP_BEST"}]}`
	if err := os.WriteFile(filepath.Join(ranked, "mod.json"), []byte(boardsManifest), 0o644); err != nil {
		t.Fatal(err)
	}
	scores, err := newLocalScores(&output.Printer{Brief: true}, []string{ranked}, "")
	if err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(t.TempDir(), "local.pb")
	if _, err := writeFixtures(&output.Printer{Brief: true}, []string{ranked}, local, "", &localPersist{}, scores); err != nil {
		t.Fatal(err)
	}
	if data, err = os.ReadFile(local); err != nil {
		t.Fatal(err)
	}
	fixtures = &control.Fixtures{}
	if err := fixtures.UnmarshalVT(data); err != nil {
		t.Fatal(err)
	}
	if len(fixtures.GetForwards()) != 1 || fixtures.GetForwards()[0].GetService() != "scores" ||
		fixtures.GetForwards()[0].GetTarget() != "this computer" {
		t.Fatalf("forwards %v, want scores to this computer", fixtures.GetForwards())
	}
	scores.follow(func(*control.HostEvent) {})(&control.HostEvent{Body: &control.HostEvent_Joined{
		Joined: &control.PlayerJoined{Slot: 0, Name: "Pilot", SteamId: 7, Generation: 1},
	}})
	answer := scores.answer(refuseCall)
	me := &scorespb.ScoreConnection{Slot: 0, SteamId: 7, Generation: 1, Proof: "bound"}
	report, _ := (&scorespb.ScoreReport{Board: "trial.time", Player: 0, Value: 41250, Connection: me}).MarshalVT()
	if _, err := answer(t.Context(), &control.ServiceCall{Mod: "trial", Service: "scores", Method: "Report", Payload: report}); err != nil {
		t.Fatal(err)
	}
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
	if _, err := answer(t.Context(), &control.ServiceCall{Mod: "trial", Service: "other"}); err == nil {
		t.Fatal("another service was answered with no forward")
	}
}

// TestForwarderNeedsASafeOrigin forwards nothing without the flag and refuses
// an origin that would send the session in the clear.
func TestForwarderNeedsASafeOrigin(t *testing.T) {
	answer, err := forwarder("")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := answer(t.Context(), &control.ServiceCall{Mod: "drills", Service: "example.drills.v1"}); err == nil {
		t.Error("a session that forwards nothing answered a call")
	}
	if _, err := forwarder("http://example.com"); err == nil {
		t.Error("a plain http origin was taken")
	}
}
