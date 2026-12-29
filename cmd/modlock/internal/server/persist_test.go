package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/moddata/persist"
	"github.com/paralin/modlock/src/host_app/control"
	persistpb "github.com/paralin/modlock/src/wasm/persist"
)

// statsManifest is a mod called slug that keeps a count of each player's wins.
func statsManifest(slug string) string {
	return `{"slug":"` + slug + `","services":[{"name":"persist"}],` +
		`"persist":[{"name":"stats","writers":"WRITERS_SERVERS","fields":{"roundsWon":{"kind":"KIND_COUNT"}}}]}`
}

// useConfig gives the test a configuration directory of its own.
func useConfig(t *testing.T) string {
	t.Helper()
	config := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "AppData"} {
		t.Setenv(name, config)
	}
	return config
}

// follow opens the records of the mod built at build, and returns them with
// what passes on the host's events to them.
func follow(t *testing.T, build string) (*localPersist, func(*control.HostEvent)) {
	t.Helper()
	records, err := newLocalPersist(&output.Printer{Brief: true}, []string{build})
	if err != nil {
		t.Fatal(err)
	}
	return records, records.follow(func(*control.HostEvent) {})
}

// enters is the event of the player of account who takes slot on the
// connection numbered generation. A bot has no account.
func enters(slot int32, account uint64, generation uint32) *control.HostEvent {
	return &control.HostEvent{Body: &control.HostEvent_Joined{Joined: &control.PlayerJoined{Slot: slot, SteamId: account, Generation: generation}}}
}

// leaves is the event of the player in slot who leaves.
func leaves(slot int32) *control.HostEvent {
	return &control.HostEvent{Body: &control.HostEvent_Left{Left: &control.PlayerLeft{Slot: slot}}}
}

// win asks answer to count one win, once for key, for the player in slot on the
// connection numbered generation.
func win(t *testing.T, answer answerer, slot int32, generation uint32, key string) error {
	t.Helper()
	payload, err := (&persistpb.UpdateRequest{Player: slot, Generation: generation, Type: "stats", UpdateKey: key, Ops: []*persistpb.Op{{Field: "roundsWon", Op: &persistpb.Op_Add{Add: 1}}}}).MarshalVT()
	if err != nil {
		t.Fatal(err)
	}
	_, err = answer(t.Context(), &control.ServiceCall{Mod: "prophunt", Service: "persist", Method: "Update", Payload: payload})
	return err
}

// TestLocalPersist answers a game session's persist calls from the project's
// files for the player the host says is in each slot, and keeps the records
// past the session.
func TestLocalPersist(t *testing.T) {
	// A player joins slot 2 and a bot slot 3.
	dir, build := writeProject(t, statsManifest("prophunt"))
	records, events := follow(t, build)
	events(enters(2, 76561197960265729, 1))
	events(enters(3, 0, 1))
	answer := records.answer(refuseCall)

	// The player's update lands in the project's file; the bot's is refused.
	if err := win(t, answer, 2, 1, "round-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".modlock", "persist", "76561197960265729.json")); err != nil {
		t.Fatal(err)
	}
	if err := win(t, answer, 3, 1, "round-1"); err == nil || !strings.Contains(err.Error(), "no player is in slot 3") {
		t.Fatalf("bot: %v", err)
	}

	// After the player leaves, the slot is empty again.
	events(leaves(2))
	if err := win(t, answer, 2, 1, "round-1"); err == nil {
		t.Fatal("a left player's slot still reaches their record")
	}
}

// TestLocalPersistForwardsTheRest keeps persist on this computer when a session
// forwards its other services.
func TestLocalPersistForwardsTheRest(t *testing.T) {
	// The fixtures send persist here and the rest to the origin.
	_, build := writeProject(t, strings.Replace(statsManifest("prophunt"), `{"name":"persist"}`, `{"name":"persist"},{"name":"example.drills.v1"}`, 1))
	records, _ := follow(t, build)
	path := filepath.Join(t.TempDir(), "fixtures.pb")
	if _, err := writeFixtures(&output.Printer{Brief: true}, []string{build}, path, "http://127.0.0.1:9", records, &localScores{}); err != nil {
		t.Fatal(err)
	}
	var targets []string
	for _, forward := range readFixtures(t, path).GetForwards() {
		targets = append(targets, forward.GetService()+" "+forward.GetTarget())
	}
	if strings.Join(targets, ", ") != "persist this computer, example.drills.v1 http://127.0.0.1:9" {
		t.Fatalf("forwards %v", targets)
	}

	// Another service's call goes to the forwarder.
	var passed []string
	answer := records.answer(func(_ context.Context, call *control.ServiceCall) ([]byte, error) {
		passed = append(passed, call.GetService())
		return nil, nil
	})
	if _, err := answer(t.Context(), &control.ServiceCall{Mod: "prophunt", Service: "example.drills.v1"}); err != nil || len(passed) != 1 {
		t.Fatalf("forwarded %v %v", passed, err)
	}
}

// TestLocalPersistDelayedRequest refuses a request made for a player who has
// since left, when it reaches the session after the next player took the
// slot, so it cannot write that player's record.
func TestLocalPersistDelayedRequest(t *testing.T) {
	dir, build := writeProject(t, statsManifest("prophunt"))
	records, events := follow(t, build)
	answer := records.answer(refuseCall)

	// A holds slot 2 on connection 1 and a request is made for them; A
	// leaves and B takes the slot on connection 2 before it arrives.
	const a, b = 76561197960265729, 76561197960265730
	events(enters(2, a, 1))
	events(leaves(2))
	events(enters(2, b, 2))

	// The delayed request is refused and B's record is never written.
	bFile := filepath.Join(dir, ".modlock", "persist", "76561197960265730.json")
	if err := win(t, answer, 2, 1, "round-1"); err == nil {
		t.Fatal("a request made for the slot's earlier player wrote the next player's record")
	}
	if _, err := os.Stat(bFile); !os.IsNotExist(err) {
		t.Fatalf("B's record was written: %v", err)
	}

	// B's own request lands.
	if err := win(t, answer, 2, 2, "round-2"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(bFile); err != nil {
		t.Fatal(err)
	}

	// A host that names no generation has every call refused.
	events(enters(2, b, 0))
	if err := win(t, answer, 2, 2, "round-3"); err == nil || !strings.Contains(err.Error(), "left slot 2") {
		t.Fatalf("a slot with no generation: %v", err)
	}
}

// TestPersistSlugSymlinkRefused refuses a built mod whose records directory
// already exists beneath Modlock's persist directory as a link elsewhere,
// before any file is made through it.
func TestPersistSlugSymlinkRefused(t *testing.T) {
	// The persist directory holds a link named for the mod's slug.
	useConfig(t)
	root := configPath("persist")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "review-mod")); err != nil {
		t.Fatal(err)
	}
	build := filepath.Join(t.TempDir(), "built")
	if err := os.MkdirAll(build, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(build, "mod.json"), []byte(statsManifest("review-mod")), 0o644); err != nil {
		t.Fatal(err)
	}

	// The directory is refused and nothing is made through the link.
	if dir, err := persistDir(build, "review-mod"); err == nil {
		t.Fatalf("records kept through a link in %q", dir)
	}
	if _, err := newLocalPersist(&output.Printer{Brief: true}, []string{build}); err == nil {
		t.Fatal("the session kept records through a link")
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("files were made outside the persist directory: %v", entries)
	}
}

// TestPersistSlugStaysInside refuses a built mod whose manifest slug would
// keep its records outside Modlock's persist directory, before any directory
// is made, on the session's path and the sandbox's.
func TestPersistSlugStaysInside(t *testing.T) {
	// A built mod outside any project names a slug that climbs out.
	config := useConfig(t)
	build := filepath.Join(t.TempDir(), "built")
	if err := os.MkdirAll(build, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(build, "mod.json"), []byte(statsManifest("../../escaped")), 0o644); err != nil {
		t.Fatal(err)
	}
	root := configPath("persist")
	if !strings.HasPrefix(root, config) {
		t.Fatalf("persist directory %s is outside the test's %s", root, config)
	}

	// The session refuses it and makes no directory for it.
	if _, err := newLocalPersist(&output.Printer{Brief: true}, []string{build}); err == nil || !strings.Contains(err.Error(), "slug") {
		t.Fatalf("session: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "../../escaped")); !os.IsNotExist(err) {
		t.Fatalf("the escaped directory was made: %v", err)
	}

	// The sandbox's directory comes from the same check.
	for _, slug := range []string{"../escaped", "a/b", "", ".", "Upper"} {
		if dir, err := persistDir(build, slug); err == nil {
			t.Fatalf("slug %q kept in %q", slug, dir)
		}
	}
	if dir, err := persistDir(build, "prop-hunt"); err != nil || dir != filepath.Join(root, "prop-hunt") {
		t.Fatalf("prop-hunt: %q %v", dir, err)
	}
}

// TestPersistProjectLinkRefused refuses a project whose .modlock or
// .modlock/persist is a link, as a mod's checkout can carry either one
// committed, before any file is made through it.
func TestPersistProjectLinkRefused(t *testing.T) {
	for _, link := range []string{".modlock", persist.Dir} {
		// The project's build sits beside its manifest, and link leads out.
		dir, build := writeProject(t, statsManifest("review-mod"))
		if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(link)), 0o755); err != nil {
			t.Fatal(err)
		}
		outside := t.TempDir()
		if err := os.Symlink(outside, filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}

		// The session and the sandbox refuse it, naming the link.
		if got, err := persistDir(build, "review-mod"); err == nil || !strings.Contains(err.Error(), filepath.Join(dir, link)) {
			t.Fatalf("%s: records kept in %q: %v", link, got, err)
		}
		if _, err := newLocalPersist(&output.Printer{Brief: true}, []string{build}); err == nil {
			t.Fatalf("%s: the session kept records through a link", link)
		}
		if entries, _ := os.ReadDir(outside); len(entries) != 0 {
			t.Fatalf("%s: files were made through the link: %v", link, entries)
		}
	}
}
