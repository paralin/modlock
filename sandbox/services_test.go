package sandbox

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/paralin/modlock/moddata/persist"
	"github.com/paralin/modlock/sandbox/hostcall"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm"
	persistpb "github.com/paralin/modlock/src/wasm/persist"
	scorespb "github.com/paralin/modlock/src/wasm/scores"
)

// TestCallService refuses a service the sandbox lacks, so a mod takes its
// no-service path instead of decoding an empty reply.
func TestCallService(t *testing.T) {
	c := newScoreCaller(t)
	if reply, want := c.serve("lobby", "setup", &wasm.Empty{}), "this host provides no service lobby"; reply.GetError() != want {
		t.Fatalf("error %q, want %q", reply.GetError(), want)
	}
}

// scoreCaller makes the score calls of a mod that declares two boards: one
// ranked for each course, and one for pairs.
type scoreCaller struct {
	*guest
	// logged is what the session logged, in order.
	logged []string
}

// newScoreCaller admits the mod to a new session.
func newScoreCaller(t *testing.T) *scoreCaller {
	t.Helper()
	c := &scoreCaller{}
	c.guest = mustGuest(t, Config{Events: func(event *control.HostEvent) {
		c.logged = append(c.logged, event.GetLog().GetText())
	}}, &Build{Manifest: &wasm.Manifest{Slug: "trial", Boards: []*scorespb.Board{{
		Name: "trial.time", Unit: scorespb.Board_UNIT_MILLISECONDS, Order: scorespb.Board_ORDER_ASCENDING,
		Keep: scorespb.Board_KEEP_BEST, Partitions: []*scorespb.Partition{{Name: "course", Values: []string{"canyon"}}},
	}, {
		Name: "trial.pairs", Unit: scorespb.Board_UNIT_NUMBER, Order: scorespb.Board_ORDER_DESCENDING,
		Keep: scorespb.Board_KEEP_BEST, TeamSize: 2,
	}}}})
	return c
}

// serve calls a service's method.
func (c *scoreCaller) serve(service, method string, payload hostcall.Message) *wasm.Reply {
	data, _ := payload.MarshalVT()
	request, _ := (&wasm.ServiceCall{Service: service, Method: method, Payload: data}).MarshalVT()
	return c.answer(&wasm.Call{Method: "CallService", Request: request})
}

// bind returns conn as the scores service binds it, or nil if it refuses.
func (c *scoreCaller) bind(conn *scorespb.ScoreConnection) *scorespb.ScoreConnection {
	reply := c.serve("scores", "Bind", conn)
	answer, bound := &wasm.ServiceReply{}, &scorespb.ScoreConnection{}
	if reply.GetError() != "" || answer.UnmarshalVT(reply.GetResponse()) != nil || bound.UnmarshalVT(answer.GetPayload()) != nil {
		return nil
	}
	return bound
}

// mustBindPlayer binds the stand-in player.
func (c *scoreCaller) mustBindPlayer(t *testing.T) *scorespb.ScoreConnection {
	t.Helper()
	me := c.bind(&scorespb.ScoreConnection{Slot: 0, SteamId: player.GetSteamId(), Generation: player.GetGeneration()})
	if me == nil || len(me.GetProof()) != 64 {
		t.Fatalf("bound %v, want a 64-character proof", me)
	}
	return me
}

// canyon is the one course of the first board.
var canyon = map[string]string{"course": "canyon"}

// mustReportRuns reports three runs of the course, the second the fastest.
func (c *scoreCaller) mustReportRuns(t *testing.T, me *scorespb.ScoreConnection) {
	t.Helper()
	for _, value := range []int64{41250, 39800, 40100} {
		report := &scorespb.ScoreReport{Board: "trial.time", Player: 0, Value: value, Partition: canyon, Key: "run" + strconv.FormatInt(value, 10), Connection: me}
		if reply := c.serve("scores", "Report", report); reply.GetError() != "" {
			t.Fatalf("report refused: %s", reply.GetError())
		}
	}
}

// TestScoreBind binds the stand-in player, and nobody for a bot's slot or a
// stale generation.
func TestScoreBind(t *testing.T) {
	c := newScoreCaller(t)
	c.mustBindPlayer(t)
	if c.bind(&scorespb.ScoreConnection{Slot: 3}) != nil || c.bind(&scorespb.ScoreConnection{Slot: 0, SteamId: player.GetSteamId(), Generation: 2}) != nil {
		t.Fatal("a bot's slot or a stale generation was bound")
	}
}

// TestScoreReport logs a score its board accepts, and refuses an undeclared
// board, an undeclared course and a forged proof.
func TestScoreReport(t *testing.T) {
	// Report the runs.
	c := newScoreCaller(t)
	me := c.mustBindPlayer(t)
	c.mustReportRuns(t, me)
	if want := "score trial.time [course=canyon]: player 0 41250"; !slices.Contains(c.logged, want) {
		t.Fatalf("logged %q, want %q", c.logged, want)
	}

	// Report what the board refuses.
	forged := me.CloneVT()
	forged.Proof = strings.Repeat("0", 64)
	for name, report := range map[string]*scorespb.ScoreReport{
		"an undeclared board":  {Board: "trial.laps", Partition: canyon, Connection: me},
		"an undeclared course": {Board: "trial.time", Partition: map[string]string{"course": "mesa"}, Connection: me},
		"a forged proof":       {Board: "trial.time", Partition: canyon, Connection: forged},
	} {
		if reply := c.serve("scores", "Report", report); reply.GetError() == "" {
			t.Errorf("%s was accepted", name)
		}
	}
}

// TestTeamScore refuses a team board's score without its teammate, and a bot,
// which binds no connection, as one.
func TestTeamScore(t *testing.T) {
	c := newScoreCaller(t)
	me := c.mustBindPlayer(t)
	pair := []*scorespb.Teammate{{Player: 3}}
	if reply := c.serve("scores", "Report", &scorespb.ScoreReport{Board: "trial.pairs", Player: 0, Value: 12, Connection: me}); reply.GetError() == "" {
		t.Fatal("a team score without its teammate was accepted")
	}
	if reply := c.serve("scores", "Report", &scorespb.ScoreReport{Board: "trial.pairs", Player: 0, Value: 12, Connection: me, Teammates: pair}); reply.GetError() == "" {
		t.Fatal("a team score with an unbound teammate was accepted")
	}
	if reply := c.serve("scores", "Read", &scorespb.BoardQuery{Board: "trial.pairs", Teammates: pair}); reply.GetError() == "" {
		t.Fatal("a read with a teammate but no player was accepted")
	}
}

// TestScoreRead reads back the best of three runs, with the player's own row.
func TestScoreRead(t *testing.T) {
	// Report the runs.
	c := newScoreCaller(t)
	me := c.mustBindPlayer(t)
	c.mustReportRuns(t, me)

	// Name the live connection as a read does, without its proof.
	live := &scorespb.ScoreConnection{Slot: me.GetSlot(), SteamId: me.GetSteamId(), Generation: me.GetGeneration()}
	reply := c.serve("scores", "Read", &scorespb.BoardQuery{Board: "trial.time", Partition: canyon, Player: new(int32(0)), Connection: live})
	answer, page := &wasm.ServiceReply{}, &scorespb.BoardPage{}
	if reply.GetError() != "" || answer.UnmarshalVT(reply.GetResponse()) != nil || page.UnmarshalVT(answer.GetPayload()) != nil {
		t.Fatalf("read %v", reply)
	}
	if len(page.GetRows()) != 1 || page.GetRows()[0].GetValue() != 39800 || page.GetRows()[0].GetCount() != 3 ||
		page.GetRows()[0].GetName() != "Player" || page.GetPlayer().GetRank() != 1 {
		t.Fatalf("page %v, want the player first at 39800 after 3 runs", page)
	}
}

// TestPersistService keeps the sandbox player's records in the directory
// the config names, answers started calls from them in the next frame, and
// reads them back in a new sandbox on the same directory, as after a
// restart. A call for a slot with no player is refused.
func TestPersistService(t *testing.T) {
	dir := t.TempDir()
	manifest := &wasm.Manifest{
		Slug:     "prophunt",
		Services: []*wasm.Service{{Name: persist.Service}},
		Persist: []*persistpb.RecordType{{
			Name:    "stats",
			Writers: persistpb.Writers_WRITERS_SERVERS,
			Fields:  map[string]*persistpb.Field{"roundsWon": {Kind: persistpb.Field_KIND_COUNT}},
		}},
	}
	start := func() (*guest, []string) {
		var logged []string
		g := mustGuest(t, Config{
			Persist: func(path, slug string) (string, error) { return dir, nil },
			Events:  func(event *control.HostEvent) { logged = append(logged, event.GetLog().GetText()) },
		}, &Build{Manifest: manifest})
		return g, logged
	}
	call := func(g *guest, method string, request hostcall.Message) *wasm.ServiceRepliedEvent {
		payload, _ := request.MarshalVT()
		started, _ := (&wasm.StartServiceCallRequest{Service: persist.Service, Method: method, Payload: payload}).MarshalVT()
		if reply := g.answer(&wasm.Call{Method: "StartServiceCall", Request: started}); reply.GetError() != "" {
			t.Fatalf("start %s: %s", method, reply.GetError())
		}
		ended := g.services.takeEnded()
		if len(ended) != 1 {
			t.Fatalf("%s ended %d times", method, len(ended))
		}
		return ended[0]
	}

	// The first sandbox names where it keeps the records and takes an update.
	g, logged := start()
	if want := "service persist: the sandbox, kept in " + dir; !slices.Equal(logged, []string{want}) {
		t.Fatalf("logged %q, want %q", logged, want)
	}
	ended := call(g, "Update", &persistpb.UpdateRequest{
		Player: 0, Generation: 1, Type: "stats", UpdateKey: "round-1",
		Ops: []*persistpb.Op{{Field: "roundsWon", Op: &persistpb.Op_Add{Add: 1}}},
	})
	if ended.GetError() != "" {
		t.Fatal(ended.GetError())
	}

	// A new sandbox on the directory reads the record back.
	g, _ = start()
	ended = call(g, "Get", &persistpb.GetRequest{Player: 0, Generation: 1, Type: "stats"})
	got := &persistpb.GetReply{}
	if err := got.UnmarshalVT(ended.GetPayload()); err != nil || got.GetRecord().GetFields()["roundsWon"].GetNumber() != 1 {
		t.Fatalf("after restart: %v %v %s", got, err, ended.GetError())
	}

	// Slot 3 holds nobody in the sandbox.
	ended = call(g, "Get", &persistpb.GetRequest{Player: 3, Generation: 1, Type: "stats"})
	if ended.GetFailure() != wasm.ServiceFailure_SERVICE_FAILURE_REFUSED || !strings.Contains(ended.GetError(), "no player is in slot 3") {
		t.Fatalf("slot 3: %v", ended)
	}
}

// TestSessionRecords keeps a mod's records in a temporary directory when the
// config names none: the mod's next instance opens the same one, and it goes
// with the session.
func TestSessionRecords(t *testing.T) {
	kept := &records{temporary: map[string]string{}}
	first, err := kept.open("", "trial")
	if err != nil {
		t.Fatal(err)
	}
	if again, err := kept.open("", "trial"); err != nil || again.Dir() != first.Dir() {
		t.Fatalf("the next instance keeps records in %v, %v, want %s", again, err, first.Dir())
	}
	other, err := kept.open("", "other")
	if err != nil || other.Dir() == first.Dir() {
		t.Fatalf("another mod keeps records in %v, %v, want its own directory", other, err)
	}
	kept.close(func(mod, text string) { t.Errorf("%s: %s", mod, text) })
	for _, store := range []*persist.Store{first, other} {
		if _, err := os.Stat(store.Dir()); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("the session left %s: %v", store.Dir(), err)
		}
	}
}

// TestServiceFixture answers a service the manifest names from the fixture
// in the mod's project, reply by method, and fails a method the fixture lacks
// and a service the manifest does not name.
func TestServiceFixture(t *testing.T) {
	// Write one fixture and name its service.
	dir := t.TempDir()
	fixture := `{"read": {"key": "slide", "steps": [1, 2]}, "save": true}`
	if err := os.WriteFile(filepath.Join(dir, "example.drills.v1.json"), []byte(fixture), 0o644); err != nil {
		t.Fatal(err)
	}
	var logged []string
	g := mustGuest(t, Config{
		Fixtures: func(string) string { return dir },
		Events:   func(event *control.HostEvent) { logged = append(logged, event.GetLog().GetText()) },
	}, &Build{Manifest: &wasm.Manifest{Slug: "trial", Services: []*wasm.Service{{Name: "example.drills.v1"}}}})
	if want := "service example.drills.v1: fixture " + filepath.Join(dir, "example.drills.v1.json"); !slices.Equal(logged, []string{want}) {
		t.Fatalf("logged %q, want %q", logged, want)
	}
	serve := func(service, method string) *wasm.Reply {
		request, _ := (&wasm.ServiceCall{Service: service, Method: method, Payload: []byte(`{"key":"slide"}`)}).MarshalVT()
		return g.answer(&wasm.Call{Method: "CallService", Request: request})
	}

	// Answer each method with its reply as compact JSON.
	for method, want := range map[string]string{"read": `{"key":"slide","steps":[1,2]}`, "save": `true`} {
		reply := serve("example.drills.v1", method)
		answer := &wasm.ServiceReply{}
		if reply.GetError() != "" || answer.UnmarshalVT(reply.GetResponse()) != nil || string(answer.GetPayload()) != want {
			t.Fatalf("%s answered %q (error %q), want %s", method, answer.GetPayload(), reply.GetError(), want)
		}
	}

	// Fail a method the fixture lacks, and a service the manifest does not name.
	if reply := serve("example.drills.v1", "list"); !strings.Contains(reply.GetError(), "has no method list") {
		t.Fatalf("a missing method answered %v", reply)
	}
	if reply, want := serve("example.other.v1", "read"), "this host provides no service example.other.v1"; reply.GetError() != want {
		t.Fatalf("error %q, want %q", reply.GetError(), want)
	}
}

// TestOwnServices answers scores from the sandbox though the project has a
// fixture for it, and says so.
func TestOwnServices(t *testing.T) {
	// Write a fixture for the sandbox's own service.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "scores.json"), []byte(`{"Read": "fixture"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var logged []string
	g := mustGuest(t, Config{
		Fixtures: func(string) string { return dir },
		Events:   func(event *control.HostEvent) { logged = append(logged, event.GetLog().GetText()) },
	}, &Build{Manifest: &wasm.Manifest{Slug: "trial", Services: []*wasm.Service{{Name: "scores"}}}})
	if want := []string{"service scores: the sandbox"}; !slices.Equal(logged, want) {
		t.Fatalf("logged %q, want %q", logged, want)
	}

	// The sandbox refuses a board the mod does not declare.
	request, _ := (&wasm.ServiceCall{Service: "scores", Method: "Read"}).MarshalVT()
	if reply := g.answer(&wasm.Call{Method: "CallService", Request: request}); reply.GetError() == "" {
		t.Fatalf("read %v, want the sandbox's refusal", reply)
	}
}

// TestStartedServiceCall answers a started call from the same fixture a
// CallService reads, and keeps each end for the next frame: the answer, the
// fixture's refusal, and a service nobody provides, which is never asked.
func TestStartedServiceCall(t *testing.T) {
	// Write one fixture and name its service.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "example.drills.v1.json"), []byte(`{"read": {"key": "slide"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	g := mustGuest(t, Config{Fixtures: func(string) string { return dir }, Events: func(*control.HostEvent) {}},
		&Build{Manifest: &wasm.Manifest{Slug: "trial", Services: []*wasm.Service{{Name: "example.drills.v1"}}}})
	start := func(service, method string) uint64 {
		request, _ := (&wasm.StartServiceCallRequest{Service: service, Method: method}).MarshalVT()
		reply := g.answer(&wasm.Call{Method: "StartServiceCall", Request: request})
		started := &wasm.ServiceCallStarted{}
		if reply.GetError() != "" || started.UnmarshalVT(reply.GetResponse()) != nil {
			t.Fatalf("start %s.%s: %v", service, method, reply)
		}
		return started.GetCall()
	}

	// Each call has its own number and ends in order.
	numbers := []uint64{start("example.drills.v1", "read"), start("example.drills.v1", "list"), start("example.other.v1", "read")}
	if !slices.Equal(numbers, []uint64{1, 2, 3}) {
		t.Fatalf("numbers %v", numbers)
	}
	want := []*wasm.ServiceRepliedEvent{
		{Call: 1, Payload: []byte(`{"key":"slide"}`)},
		{Call: 2, Failure: wasm.ServiceFailure_SERVICE_FAILURE_REFUSED, Error: "the fixture " + filepath.Join(dir, "example.drills.v1.json") + " has no method list"},
		{Call: 3, Failure: wasm.ServiceFailure_SERVICE_FAILURE_UNAVAILABLE, Error: "this host provides no service example.other.v1"},
	}
	if ended := g.services.takeEnded(); !slices.EqualFunc(ended, want, (*wasm.ServiceRepliedEvent).EqualVT) {
		t.Fatalf("ended %v, want %v", ended, want)
	}
	if ended := g.services.takeEnded(); len(ended) != 0 {
		t.Fatalf("ended again %v, want none", ended)
	}
}

// TestServiceProviders starts mods in a project's build that name services:
// the sandbox names each service's provider before the mod starts, starts a
// mod whose optional service nobody provides, and refuses to start one whose
// needed service nobody provides, naming it.
func TestServiceProviders(t *testing.T) {
	// Each case's mod names services, one of which has a fixture.
	build := buildHello(t)
	cases := []struct {
		name     string
		services string
		want     []string
	}{{
		name:     "optional missing",
		services: `[{"name": "example.drills.v1"}, {"name": "example.ghosts.v1", "optional": true}]`,
		want: []string{
			modLog("service example.drills.v1: fixture %s"),
			modLog("service example.ghosts.v1: nobody (optional)"),
			modLog("joined Player"),
			(&control.HostEvent{Body: &control.HostEvent_Started{Started: &control.ModStarted{Mod: "hello"}}}).String(),
		},
	}, {
		name:     "needed missing",
		services: `[{"name": "example.drills.v1"}, {"name": "example.ghosts.v1"}]`,
		want: []string{
			modLog("service example.drills.v1: fixture %s"),
			modLog("service example.ghosts.v1: nobody"),
			(&control.HostEvent{Body: &control.HostEvent_Failed{Failed: &control.ModFailed{
				Mod:   "hello",
				Error: "the mod needs service example.ghosts.v1, which nobody provides here; add services/example.ghosts.v1.json",
			}}}).String(),
		},
	}}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Lay out the project's one fixture.
			fixtures := filepath.Join(t.TempDir(), FixtureDir)
			if err := os.Mkdir(fixtures, 0o755); err != nil {
				t.Fatal(err)
			}
			fixture := filepath.Join(fixtures, "example.drills.v1.json")
			if err := os.WriteFile(fixture, []byte(`{"read": null}`), 0o644); err != nil {
				t.Fatal(err)
			}

			// The providers come first, then the start or the refusal.
			writeHelloManifest(t, build, `, "services": `+c.services)
			events := playToJoin(t, build, fixtures)
			want := slices.Clone(c.want)
			for i := range want {
				want[i] = strings.ReplaceAll(want[i], "%s", fixture)
			}
			if !slices.Equal(events, want) {
				t.Fatalf("got events\n%q\nwant\n%q", events, want)
			}
		})
	}
}

// playToJoin plays the mod in build until the player joins, with its service
// fixtures in the directory fixtures, and returns what it reported besides.
func playToJoin(t *testing.T, build, fixtures string) []string {
	// Start the session, keeping the mod's events.
	t.Helper()
	var mu sync.Mutex
	var events []string
	joined := make(chan struct{})
	box := Start(compileOnAllCPUs(), Config{
		Mods: []string{build},
		Fixtures: func(path string) string {
			if path != build {
				t.Errorf("fixtures asked for %s, want %s", path, build)
			}
			return fixtures
		},
		Events: func(event *control.HostEvent) {
			mu.Lock()
			defer mu.Unlock()
			switch {
			case event.GetJoined() != nil:
				close(joined)
			case event.GetReady() == nil:
				events = append(events, event.String())
			}
		},
	})

	// Run it to its end.
	<-joined
	box.Stop()
	if err := box.Wait(); err != nil {
		t.Fatal(err)
	}
	return events
}

// modLog is the host event of one sandbox line about the hello mod.
func modLog(text string) string {
	return (&control.HostEvent{Body: &control.HostEvent_Log{Log: &control.ModLog{Mod: "hello", Text: text}}}).String()
}
