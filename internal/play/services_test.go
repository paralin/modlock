package play

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/paralin/modlock/internal/report"
	"github.com/paralin/modlock/persist"
	"github.com/paralin/modlock/publish"
	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/src/host_app/control"
	persistpb "github.com/paralin/modlock/src/wasm/persist"
	scorespb "github.com/paralin/modlock/src/wasm/scores"
)

// records is a manifest that keeps a record type.
const records = `"services":[{"name":"persist"},{"name":"example.drills.v1"}],` +
	`"persist":[{"name":"stats","writers":"WRITERS_SERVERS","fields":{"roundsWon":{"kind":"KIND_COUNT"}}}]`

// makeProject writes a project of the mod slug whose manifest also holds rest,
// with a build of it, and returns the project's directory and the build's.
func makeProject(t *testing.T, slug, rest string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	built := filepath.Join(dir, project.BuildDir)
	for _, file := range []string{filepath.Join(dir, project.ManifestFile), filepath.Join(built, project.ManifestFile)} {
		write(t, file, `{"slug":"`+slug+`",`+rest+`}`)
	}
	return dir, built
}

// makeBuilt writes a built mod outside a project.
func makeBuilt(t *testing.T, slug, rest string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "built")
	write(t, filepath.Join(dir, project.ManifestFile), `{"slug":"`+slug+`",`+rest+`}`)
	return dir
}

// write writes content to path, creating its directory.
func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// open returns the services of the mods built in dirs, and the lines they
// reported.
func open(t *testing.T, origin string, dirs ...string) (*services, []string, error) {
	t.Helper()
	mods, err := readMods(dirs)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	s, err := newServices(mods, origin, "", func(one report.Report) { lines = append(lines, one.Line().Text) })
	return s, lines, err
}

// join and leave are the host's events of a player in slot.
func join(slot int32, account uint64, generation uint32, name string) *control.HostEvent {
	joined := &control.PlayerJoined{Slot: slot, SteamId: account, Generation: generation, Name: name}
	return &control.HostEvent{Body: &control.HostEvent_Joined{Joined: joined}}
}

func leave(slot int32) *control.HostEvent {
	return &control.HostEvent{Body: &control.HostEvent_Left{Left: &control.PlayerLeft{Slot: slot}}}
}

// config makes a fresh configuration directory and returns where it keeps
// records.
func config(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("AppData", dir)
	root := configPath("persist")
	if !strings.HasPrefix(root, dir) {
		t.Fatalf("records go to %s, outside the test's %s", root, dir)
	}
	return root
}

// TestServicesOfAProject checks that a session says who answers each service
// a mod names, and hands the host the project's fixtures in method order.
func TestServicesOfAProject(t *testing.T) {
	// A project names a needed service with a fixture, an optional one without,
	// and a needed one without.
	dir, built := makeProject(t, "drills", `"services":[{"name":"example.drills.v1"},`+
		`{"name":"example.ghosts.v1","optional":true},{"name":"example.scores.v1"}]`)
	fixture := filepath.Join(dir, "services", "example.drills.v1.json")
	write(t, fixture, `{"read": { "key": "slide" }, "save": true}`)
	s, lines, err := open(t, "", built)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{
		"drills: service example.drills.v1: fixture " + fixture,
		"drills: service example.ghosts.v1: nobody (optional)",
		"drills: service example.scores.v1: nobody; the mod needs it, so add " + filepath.Join("services", "example.scores.v1.json"),
	}; !slices.Equal(lines, want) {
		t.Errorf("said %q, want %q", lines, want)
	}

	// The file the host reads holds each method's compact reply.
	path, err := s.write(filepath.Join(t.TempDir(), "fixtures.pb"))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	fixtures := &control.Fixtures{}
	if err != nil || fixtures.UnmarshalVT(data) != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var got []string
	for _, each := range fixtures.GetFixtures() {
		got = append(got, each.GetMod()+" "+each.GetService()+" "+each.GetMethod()+" "+string(each.GetPayload())+" "+each.GetSource())
	}
	if want := []string{
		"drills example.drills.v1 read {\"key\":\"slide\"} " + fixture,
		"drills example.drills.v1 save true " + fixture,
	}; !slices.Equal(got, want) {
		t.Errorf("fixtures %q, want %q", got, want)
	}

	// A built mod outside a project has no fixtures, so the host needs no file.
	if s, _, err = open(t, "", dir); err != nil {
		t.Fatal(err)
	}
	if path, err := s.write(filepath.Join(t.TempDir(), "none.pb")); err != nil || path != "" {
		t.Errorf("wrote %q, %v, want no file", path, err)
	}
}

// TestServicesForward checks that an origin gets every service a mod names,
// fixture or not, except its records, and that an origin that would send the
// sign-in in the clear is refused.
func TestServicesForward(t *testing.T) {
	config(t)
	const origin = "http://127.0.0.1:9"
	_, built := makeProject(t, "tag-game", records)
	s, _, err := open(t, origin, built)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, each := range s.fixtures.GetForwards() {
		got = append(got, each.GetService()+" "+each.GetTarget())
	}
	if want := []string{"persist this computer", "example.drills.v1 " + origin}; !slices.Equal(got, want) {
		t.Errorf("forwards %q, want %q", got, want)
	}
	if _, _, err := open(t, "http://example.com", built); err == nil {
		t.Error("a plain http origin was taken")
	}
}

// TestLocalBoards checks that a mod that declares boards has its scores ranked
// on this computer: a report posts an entry, and a read returns it under its
// player's name after they left.
func TestLocalBoards(t *testing.T) {
	// Open the boards.
	built := makeBuilt(t, "trial", `"boards":[{"name":"trial.time","unit":"UNIT_MILLISECONDS","order":"ORDER_ASCENDING","keep":"KEEP_BEST"}]`)
	s, _, err := open(t, "", built)
	if err != nil {
		t.Fatal(err)
	}
	if forwards := s.fixtures.GetForwards(); len(forwards) != 1 || forwards[0].GetService() != "scores" || forwards[0].GetTarget() != here {
		t.Fatalf("forwards %v, want scores to this computer", forwards)
	}

	// Post a score, and read it back.
	s.follow(join(0, 7, 1, "Pilot"))
	s.follow(leave(0))
	call := func(method string, request interface{ MarshalVT() ([]byte, error) }) []byte {
		t.Helper()
		payload, _ := request.MarshalVT()
		reply, err := s.answer(t.Context(), &control.ServiceCall{Mod: "trial", Service: "scores", Method: method, Payload: payload})
		if err != nil {
			t.Fatal(err)
		}
		return reply
	}
	me := &scorespb.ScoreConnection{Slot: 0, SteamId: 7, Generation: 1, Proof: "bound"}
	call("Report", &scorespb.ScoreReport{Board: "trial.time", Player: 0, Value: 41250, Connection: me})
	page := &scorespb.BoardPage{}
	if err := page.UnmarshalVT(call("Read", &scorespb.BoardQuery{Board: "trial.time"})); err != nil {
		t.Fatal(err)
	}
	if rows := page.GetRows(); len(rows) != 1 || rows[0].GetValue() != 41250 || rows[0].GetName() != "Pilot" {
		t.Fatalf("read %v, want Pilot's 41250", rows)
	}

	// Nobody answers another service.
	if _, err := s.answer(t.Context(), &control.ServiceCall{Mod: "trial", Service: "other"}); err == nil {
		t.Fatal("another service was answered with no forward")
	}
}

// TestLocalRecords checks that a mod's records reach the player who holds the
// slot on the connection the call names, and nobody else, and stay in the
// project's files.
func TestLocalRecords(t *testing.T) {
	// Two players take slot 2 in turn, and a bot holds slot 3.
	const first, second = 76561197960265729, 76561197960265730
	dir, built := makeProject(t, "tag-game", records)
	s, _, err := open(t, "", built)
	if err != nil {
		t.Fatal(err)
	}
	update := func(slot int32, generation uint32, key string) error {
		payload, _ := (&persistpb.UpdateRequest{Player: slot, Generation: generation, Type: "stats", UpdateKey: key, Ops: []*persistpb.Op{{Field: "roundsWon", Op: &persistpb.Op_Add{Add: 1}}}}).MarshalVT()
		_, err := s.answer(t.Context(), &control.ServiceCall{Mod: "tag-game", Service: "persist", Method: "Update", Payload: payload})
		return err
	}
	kept := func(account string) bool {
		_, err := os.Stat(filepath.Join(dir, ".modlock", "persist", account+".json"))
		return err == nil
	}
	s.follow(join(2, first, 1, "First"))
	s.follow(join(3, 0, 1, "Bot"))

	// The player's update lands in the project's file; the bot's is refused.
	if err := update(2, 1, "round-1"); err != nil || !kept("76561197960265729") {
		t.Fatalf("the first player's record: %v", err)
	}
	if err := update(3, 1, "round-1"); err == nil || !strings.Contains(err.Error(), "no player is in slot 3") {
		t.Fatalf("bot: %v", err)
	}

	// The slot is empty once its player leaves. A request made for that player
	// that arrives after the next one took the slot changes nothing.
	s.follow(leave(2))
	if update(2, 1, "round-2") == nil {
		t.Fatal("a left player's slot still reaches their record")
	}
	s.follow(join(2, second, 2, "Second"))
	if update(2, 1, "round-2") == nil || kept("76561197960265730") {
		t.Fatal("a request for the slot's earlier player wrote the next player's record")
	}
	if err := update(2, 2, "round-3"); err != nil || !kept("76561197960265730") {
		t.Fatalf("the second player's record: %v", err)
	}

	// A host that names no generation has every call refused.
	s.follow(join(2, second, 0, "Second"))
	if err := update(2, 2, "round-4"); err == nil || !strings.Contains(err.Error(), "left slot 2") {
		t.Fatalf("a slot with no generation: %v", err)
	}
}

// TestRecordsStayInside refuses to keep a mod's records anywhere but its own
// directory: neither a slug that climbs out nor a link that leads out gets a
// file made through it.
func TestRecordsStayInside(t *testing.T) {
	// Refuse a slug that is not one, before any directory is made.
	root := config(t)
	built := makeBuilt(t, "../../escaped", records)
	if _, _, err := open(t, "", built); err == nil || !strings.Contains(err.Error(), "slug") {
		t.Fatalf("an escaping slug: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "../../escaped")); !os.IsNotExist(err) {
		t.Fatalf("the escaped directory was made: %v", err)
	}
	for _, slug := range []string{"../escaped", "a/b", "", ".", "Upper"} {
		if dir, err := persistDir(built, slug); err == nil {
			t.Errorf("slug %q kept in %q", slug, dir)
		}
	}
	if dir, err := persistDir(built, "prop-hunt"); err != nil || dir != filepath.Join(root, "prop-hunt") {
		t.Errorf("prop-hunt: %q %v", dir, err)
	}

	// Refuse a link in the place of each directory, which a checkout can carry.
	outside := t.TempDir()
	dir, inProject := makeProject(t, "review-mod", records)
	other, inOther := makeProject(t, "review-mod", records)
	for link, built := range map[string]string{
		filepath.Join(root, "review-mod"): makeBuilt(t, "review-mod", records),
		filepath.Join(dir, ".modlock"):    inProject,
		filepath.Join(other, persist.Dir): inOther,
	} {
		if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, link); err != nil {
			t.Fatal(err)
		}
		if _, _, err := open(t, "", built); err == nil || !strings.Contains(err.Error(), link) {
			t.Errorf("%s: %v, want a refusal that names the link", link, err)
		}
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Errorf("files were made through a link: %v", entries)
	}
}

// TestForwarderSendsTheSignIn forwards a service call with the saved sign-in
// token and returns the service's payload.
func TestForwarderSendsTheSignIn(t *testing.T) {
	// Answer the call the mod makes.
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		call := &publish.ServiceCall{}
		if err != nil || call.UnmarshalVT(body) != nil {
			t.Errorf("read the call: %v", err)
		}
		want := &publish.ServiceCall{Mod: "drills", Service: "example.drills.v1", Method: "read", Payload: []byte("1")}
		if r.Header.Get("Authorization") != "Bearer given" || !call.EqualVT(want) {
			t.Errorf("the service got %v with %q", call, r.Header.Get("Authorization"))
		}
		data, _ := (&publish.ServiceAnswer{Payload: []byte("2")}).MarshalVT()
		_, _ = w.Write(data)
	}))
	defer service.Close()

	// Save a sign-in to it and open the services with forwarding.
	dir := t.TempDir()
	sessionPath := filepath.Join(dir, "session.json")
	data, err := (&publish.Session{Origin: service.URL, Token: "given", ExpiresAt: time.Now().Add(time.Hour).UnixMilli()}).MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sessionPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	_, built := makeProject(t, "drills", `"services":[{"name":"example.drills.v1"}]`)
	mods, err := readMods([]string{built})
	if err != nil {
		t.Fatal(err)
	}
	s, err := newServices(mods, service.URL, sessionPath, func(report.Report) {})
	if err != nil {
		t.Fatal(err)
	}
	reply, err := s.answer(t.Context(), &control.ServiceCall{Mod: "drills", Service: "example.drills.v1", Method: "read", Payload: []byte("1")})
	if err != nil || string(reply) != "2" {
		t.Errorf("the service answered %q, %v", reply, err)
	}
}

// TestWriteFixturesForwards forwards every service a mod names to the origin
// given, fixture or not.
func TestWriteFixturesForwards(t *testing.T) {
	// Write the host's file.
	dir, built := makeProject(t, "drills", `"services":[{"name":"example.drills.v1"},`+
		`{"name":"example.ghosts.v1","optional":true},{"name":"example.scores.v1"}]`)
	write(t, filepath.Join(dir, "services", "example.drills.v1.json"), `{"read": true}`)
	s, lines, err := open(t, "http://127.0.0.1:9", built)
	if err != nil {
		t.Fatal(err)
	}
	path, err := s.write(filepath.Join(t.TempDir(), "forwarded.pb"))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	fixtures := &control.Fixtures{}
	if err != nil || fixtures.UnmarshalVT(data) != nil {
		t.Fatalf("read %s: %v", path, err)
	}

	// It holds forwards alone, and the person reads each.
	printed := strings.Join(lines, "\n")
	var got []string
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
}

// TestLocalPersistForwardsTheRest keeps persist on this computer when a session
// forwards its other services.
func TestLocalPersistForwardsTheRest(t *testing.T) {
	// Answer the forwarded service call.
	var passed []string
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		call := &publish.ServiceCall{}
		if call.UnmarshalVT(body) == nil {
			passed = append(passed, call.GetService())
		}
		data, _ := (&publish.ServiceAnswer{Payload: []byte("ok")}).MarshalVT()
		_, _ = w.Write(data)
	}))
	defer service.Close()
	sessionPath := filepath.Join(t.TempDir(), "session.json")
	saved, _ := (&publish.Session{Origin: service.URL, Token: "given", ExpiresAt: time.Now().Add(time.Hour).UnixMilli()}).MarshalJSON()
	write(t, sessionPath, string(saved))

	// Persist stays local while another service forwards to the origin.
	_, built := makeProject(t, "prophunt", records)
	mods, err := readMods([]string{built})
	if err != nil {
		t.Fatal(err)
	}
	s, err := newServices(mods, service.URL, sessionPath, func(report.Report) {})
	if err != nil {
		t.Fatal(err)
	}
	var targets []string
	for _, forward := range s.fixtures.GetForwards() {
		targets = append(targets, forward.GetService()+" "+forward.GetTarget())
	}
	if want := "persist this computer, example.drills.v1 " + service.URL; strings.Join(targets, ", ") != want {
		t.Fatalf("forwards %v, want %s", targets, want)
	}
	if _, err := s.answer(t.Context(), &control.ServiceCall{Mod: "prophunt", Service: "example.drills.v1"}); err != nil || len(passed) != 1 {
		t.Fatalf("forwarded %v %v", passed, err)
	}
}
