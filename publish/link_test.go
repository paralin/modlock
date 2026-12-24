package publish

import (
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pkg/errors"

	"github.com/paralin/modlock/src/wasm"
)

// linkCode is the one code the test service trades for linkKey.
const linkCode = "code-1"

// linkKey is the key the test service issues.
const linkKey = "hlk_demo.1.secret"

// linkService implements the service's link routes. Each events connection
// takes the next of its scripts.
type linkService struct {
	*httptest.Server
	// t is the running test.
	t *testing.T

	// mu guards the fields below.
	mu sync.Mutex
	// position is the place in the events that a key comes with.
	position string
	// redeemed is true once the code was used.
	redeemed bool
	// ended is true once the link ended.
	ended bool
	// after holds the position each events connection asked for.
	after []string
	// scripts answer the events connections in order. Without one, a
	// connection stays open and silent.
	scripts []func(w http.ResponseWriter, r *http.Request)
	// said holds the lines posted, and dropSays how many posts to cut off.
	said     []*PlaytestSay
	dropSays int
	// uploads holds the files of each published archive.
	uploads [][]string
	// versions are the published versions.
	versions []string
}

// newLinkService starts the service and links to it in a new directory. Its
// key comes without a position.
func newLinkService(t *testing.T) (*linkService, *Links, *Link) {
	t.Helper()
	return newLinkServiceAt(t, "")
}

// newLinkServiceAt does the same with a key that comes with position.
func newLinkServiceAt(t *testing.T, position string) (*linkService, *Links, *Link) {
	// Start the service.
	t.Helper()
	s := &linkService{t: t, position: position}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(func() {
		s.CloseClientConnections()
		s.Close()
	})

	// Redeem its code.
	links := &Links{Dir: filepath.Join(t.TempDir(), "links")}
	link, err := links.Redeem(t.Context(), s.URL, linkCode)
	if err != nil {
		t.Fatal(err)
	}
	return s, links, link
}

// serve answers one request.
func (s *linkService) serve(w http.ResponseWriter, r *http.Request) {
	// Trade the code once.
	if r.URL.Path == linkRedeemPath {
		body, _ := io.ReadAll(r.Body)
		redeem := &LinkRedeem{}
		s.mu.Lock()
		defer s.mu.Unlock()
		if redeem.UnmarshalVT(body) != nil || redeem.GetCode() != linkCode || s.redeemed {
			s.refuse(w, http.StatusUnauthorized, "that code was used or has expired")
			return
		}
		s.redeemed = true
		s.answer(w, &LinkKey{Key: linkKey, Slug: "demo", ModName: "Demo\x1b[31m", Repository: "https://example.com/demo.git", Position: s.position})
		return
	}

	// Refuse any other key, and every key once the link ended.
	s.mu.Lock()
	ended := s.ended
	s.mu.Unlock()
	if ended || r.Header.Get("Authorization") != "Bearer "+linkKey {
		s.refuse(w, http.StatusUnauthorized, "link_ended")
		return
	}
	if r.URL.Path == linkEventsPath {
		s.events(w, r)
		return
	}

	// Answer the other routes.
	s.mu.Lock()
	defer s.mu.Unlock()
	problem := &Problem{Id: "p 1/2", Message: "boom\x1b]0;x\x07", LastError: "boom\n\tat main.ts:3\x1b[2J", LastLog: []string{"before\r\nboom"}}
	switch r.URL.EscapedPath() {
	case linkProblemsPath:
		s.answer(w, &DiagnosticsResponse{Problems: []*Problem{problem}})
	case linkProblemsPath + "/p%201%2F2":
		s.answer(w, problem)
	case linkLogsPath:
		s.answer(w, &LogsResponse{Entries: []*LogEntry{{Line: r.URL.Query().Get("lobby") + "/" + r.URL.Query().Get("grep")}}})
	case linkLobbiesPath:
		s.answer(w, &LobbiesResponse{Lobbies: []*LiveLobby{{LobbyId: "lobby-1"}}})
	case linkReleasesPath:
		releases := &Releases{}
		for _, version := range s.versions {
			releases.Releases = append(releases.Releases, &Release{Version: version})
		}
		s.answer(w, releases)
	case linkPublishPath:
		s.uploads = append(s.uploads, tarNames(s.t, r.Body))
		s.answer(w, &Release{Slug: "demo", Version: "1.0.1-play.1", Prerelease: true})
	case linkSayPath:
		body, _ := io.ReadAll(r.Body)
		say := &PlaytestSay{}
		if err := say.UnmarshalVT(body); err != nil {
			s.t.Error(err)
		}
		s.said = append(s.said, say)
		if s.dropSays > 0 {
			s.dropSays--
			panic(http.ErrAbortHandler)
		}
		s.answer(w, &PlaytestSaid{})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// events runs the next script for one events connection.
func (s *linkService) events(w http.ResponseWriter, r *http.Request) {
	// Record the position and take the script.
	s.mu.Lock()
	s.after = append(s.after, r.URL.Query().Get("after"))
	var script func(http.ResponseWriter, *http.Request)
	if len(s.scripts) != 0 {
		script, s.scripts = s.scripts[0], s.scripts[1:]
	}
	s.mu.Unlock()

	// Run it, or hold the connection open.
	if script != nil {
		script(w, r)
		return
	}
	w.WriteHeader(http.StatusOK)
	_ = http.NewResponseController(w).Flush()
	<-r.Context().Done()
}

// script sets the answers to the next events connections.
func (s *linkService) script(scripts ...func(http.ResponseWriter, *http.Request)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.scripts = scripts
}

// positions returns the position each events connection asked for.
func (s *linkService) positions() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.after)
}

// answer writes message as the body.
func (s *linkService) answer(w http.ResponseWriter, message interface{ MarshalVT() ([]byte, error) }) {
	data, err := message.MarshalVT()
	if err != nil {
		s.t.Error(err)
	}
	_, _ = w.Write(data)
}

// refuse answers status with an explanation.
func (s *linkService) refuse(w http.ResponseWriter, status int, message string) {
	data, _ := (&Error{Code: "refused", Message: message}).MarshalVT()
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

// send returns a script that sends events, then holds the connection open
// when hold is set and drops it otherwise. A nil event is a keepalive.
func send(hold bool, events ...*PlaytestEvent) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		for _, event := range events {
			var data []byte
			if event != nil {
				data, _ = event.MarshalVT()
			}
			_, _ = w.Write(binary.LittleEndian.AppendUint32(nil, uint32(len(data))))
			_, _ = w.Write(data)
			_ = http.NewResponseController(w).Flush()
		}
		if hold {
			<-r.Context().Done()
		}
	}
}

// chat returns a chat event at position.
func chat(position, text string) *PlaytestEvent {
	return &PlaytestEvent{Position: position, Body: &PlaytestEvent_Chat{Chat: &PlaytestChat{SteamId: 76561198000000001, Name: "Ada", Text: text}}}
}

// recorder keeps the batches a watch prints, as the text of each event.
type recorder struct {
	// batches holds each batch, with the case of an event other than chat.
	batches [][]string
	// fail makes the next print fail.
	fail bool
}

// print records one batch.
func (r *recorder) print(events []*PlaytestEvent) error {
	// Fail as a closed pipe would.
	if r.fail {
		r.fail = false
		return errors.New("broken pipe")
	}

	// Name each event.
	var batch []string
	for _, event := range events {
		switch {
		case event.GetChat() != nil:
			batch = append(batch, event.GetChat().GetText())
		case event.GetMissed() != nil:
			batch = append(batch, "missed")
		default:
			batch = append(batch, "position")
		}
	}
	r.batches = append(r.batches, batch)
	return nil
}

// newWatch returns a watch with short waits that prints to r.
func newWatch(links *Links, link *Link, r *recorder) *PlaytestWatch {
	w := NewPlaytestWatch(links, link, r.print, func(error) {})
	w.settle, w.idle, w.backoff = 60*time.Millisecond, 2*time.Second, 5*time.Millisecond
	return w
}

// run runs one watch to its end and returns its error.
func run(t *testing.T, w *PlaytestWatch) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	return w.Run(ctx, false)
}

// TestRedeem trades a code once, saves the key privately beside the sign-in,
// and refuses a second use.
func TestRedeem(t *testing.T) {
	// Link, and check what was saved and who can read it.
	_, links, link := newLinkService(t)
	if link.GetSlug() != "demo" || link.GetModName() != "Demo[31m" || link.GetRepository() != "https://example.com/demo.git" {
		t.Fatalf("linked to %v", link.GetSlug())
	}
	saved, err := links.Open("demo")
	if err != nil || !saved.EqualVT(link) {
		t.Fatalf("saved link differs: %v", err)
	}
	info, err := os.Stat(links.path("demo", linkSuffix))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the link's file has mode %v: %v", info.Mode(), err)
	}
	if slugs, err := links.Slugs(); err != nil || !slices.Equal(slugs, []string{"demo"}) {
		t.Fatalf("linked mods %v, %v", slugs, err)
	}

	// The code works once, and a refusal keeps the saved link.
	if _, err := links.Redeem(t.Context(), link.GetOrigin(), linkCode); err == nil || err.Error() != "that code was used or has expired" {
		t.Fatalf("second use: %v", err)
	}
	if again, err := links.Open("demo"); err != nil || !again.EqualVT(link) {
		t.Fatalf("the refused code changed the link: %v", err)
	}

	// A slug that names another directory is refused.
	if _, err := links.Open("../demo"); err == nil {
		t.Fatal("a slug left the directory")
	}
}

// TestWatchBatchAndAcknowledge prints events that arrive together as one
// batch, and asks for the events after it only on the next run.
func TestWatchBatchAndAcknowledge(t *testing.T) {
	// The first run takes the whole batch around a keepalive.
	s, links, link := newLinkService(t)
	r := &recorder{}
	s.script(send(true, nil, chat("b.1", "one"), nil, chat("b.2", "two")), send(true, chat("b.3", "three")))
	if err := run(t, newWatch(links, link, r)); err != nil {
		t.Fatal(err)
	}

	// The second acknowledges it and takes the next.
	if err := run(t, newWatch(links, link, r)); err != nil {
		t.Fatal(err)
	}
	if want := []string{"one", "two"}; len(r.batches) != 2 || !slices.Equal(r.batches[0], want) || !slices.Equal(r.batches[1], []string{"three"}) {
		t.Fatalf("printed %v", r.batches)
	}
	if after := s.positions(); !slices.Equal(after, []string{"", "b.2"}) {
		t.Fatalf("asked after %q", after)
	}
}

// TestWatchRepeatsUnprintedBatch prints a batch again, without asking the
// service, when the run that received it stopped before it was printed.
func TestWatchRepeatsUnprintedBatch(t *testing.T) {
	// Stop the first run while it prints.
	s, links, link := newLinkService(t)
	r := &recorder{fail: true}
	s.script(send(true, chat("b.1", "one"), chat("b.2", "two")), send(true, chat("b.3", "three")))
	if err := run(t, newWatch(links, link, r)); err == nil {
		t.Fatal("a failed print was not reported")
	}

	// The next run prints the same batch, and the one after moves on.
	for range 2 {
		if err := run(t, newWatch(links, link, r)); err != nil {
			t.Fatal(err)
		}
	}
	if len(r.batches) != 2 || !slices.Equal(r.batches[0], []string{"one", "two"}) || !slices.Equal(r.batches[1], []string{"three"}) {
		t.Fatalf("printed %v", r.batches)
	}
	if after := s.positions(); !slices.Equal(after, []string{"", "b.2"}) {
		t.Fatalf("asked after %q", after)
	}
}

// TestWatchAgain prints the last batch again as often as asked, without the
// service, and leaves the next run to acknowledge it and move on.
func TestWatchAgain(t *testing.T) {
	// Before any batch there is nothing to print.
	s, links, link := newLinkService(t)
	r := &recorder{}
	if found, err := newWatch(links, link, r).Again(); found || err != nil {
		t.Fatalf("found a batch %v before the first: %v", found, err)
	}

	// Print one batch, then the same one twice more.
	s.script(send(true, chat("b.1", "one"), chat("b.2", "two")), send(true, chat("b.3", "three")))
	if err := run(t, newWatch(links, link, r)); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if found, err := newWatch(links, link, r).Again(); !found || err != nil {
			t.Fatalf("found the batch %v: %v", found, err)
		}
	}
	if after := s.positions(); len(after) != 1 {
		t.Fatalf("asked the service after %q", after)
	}

	// The next run acknowledges it and takes the next batch.
	if err := run(t, newWatch(links, link, r)); err != nil {
		t.Fatal(err)
	}
	first := []string{"one", "two"}
	if !slices.EqualFunc(r.batches, [][]string{first, first, first, {"three"}}, slices.Equal) {
		t.Fatalf("printed %v", r.batches)
	}
	if after := s.positions(); !slices.Equal(after, []string{"", "b.2"}) {
		t.Fatalf("asked after %q", after)
	}
}

// TestWatchDropBeforeFirstEvent resumes at the position the service gave when
// the stream drops before any event, in the same run and in the next one.
func TestWatchDropBeforeFirstEvent(t *testing.T) {
	// Drop the stream after the position alone, then after a missed event.
	s, links, link := newLinkService(t)
	r := &recorder{}
	s.script(
		send(false, &PlaytestEvent{Position: "a.0"}),
		send(true, &PlaytestEvent{Position: "b.0", Body: &PlaytestEvent_Missed{Missed: &PlaytestMissed{}}}, chat("b.1", "one")),
	)
	if err := run(t, newWatch(links, link, r)); err != nil {
		t.Fatal(err)
	}
	if after := s.positions(); !slices.Equal(after, []string{"", "a.0"}) {
		t.Fatalf("asked after %q", after)
	}
	if got := slices.Concat(r.batches...); !slices.Equal(slices.DeleteFunc(got, func(e string) bool { return e == "position" }), []string{"missed", "one"}) {
		t.Fatalf("printed %v", r.batches)
	}

	// A run that stops with only a position leaves it for the next.
	w := newWatch(links, link, r)
	s.script(send(true, &PlaytestEvent{Position: "c.0"}), send(true, chat("c.1", "two")))
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	if err := w.Run(ctx, false); !errors.Is(err, context.Canceled) {
		t.Fatalf("stopped with %v", err)
	}
	if err := run(t, newWatch(links, link, r)); err != nil {
		t.Fatal(err)
	}
	if after := s.positions(); !slices.Equal(after[2:], []string{"b.1", "c.0"}) {
		t.Fatalf("asked after %q", after)
	}
}

// TestWatchStartsAtLink asks from the link's own position on every connection
// until an event moves it, so a first stream that drops at once loses nothing.
func TestWatchStartsAtLink(t *testing.T) {
	// Drop the first stream before it carries anything.
	s, links, link := newLinkServiceAt(t, "a.7")
	r := &recorder{}
	s.script(send(false), send(true, chat("a.8", "one")))
	if err := run(t, newWatch(links, link, r)); err != nil {
		t.Fatal(err)
	}
	if after := s.positions(); !slices.Equal(after, []string{"a.7", "a.7"}) || len(r.batches) != 1 {
		t.Fatalf("asked after %q and printed %v", after, r.batches)
	}

	// A new link starts at its own position, and drops the old link's batch.
	s.mu.Lock()
	s.position, s.redeemed = "b.2", false
	s.mu.Unlock()
	link, err := links.Redeem(t.Context(), s.URL, linkCode)
	if err != nil {
		t.Fatal(err)
	}
	s.script(send(true, chat("b.3", "two")))
	if err := run(t, newWatch(links, link, r)); err != nil {
		t.Fatal(err)
	}
	if after := s.positions(); after[len(after)-1] != "b.2" || !slices.Equal(r.batches[1], []string{"two"}) {
		t.Fatalf("asked after %q and printed %v", after, r.batches)
	}
}

// TestWatchReconnects connects again after a restart's refusals, a dropped
// stream, a cut-off event and silence, and loses or repeats no event.
func TestWatchReconnects(t *testing.T) {
	// Count the drops, and stop at the last event.
	s, links, link := newLinkService(t)
	r := &recorder{}
	drops := 0
	w := newWatch(links, link, r)
	w.lost = func(error) { drops++ }
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	w.print = func(events []*PlaytestEvent) error {
		err := r.print(events)
		if events[len(events)-1].GetPosition() == "a.4" {
			cancel()
		}
		return err
	}

	// Script each kind of drop between events.
	s.script(
		func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) },
		send(false, chat("a.1", "one")),
		func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte{200, 0, 0, 0, 1, 2}) },
		send(true, chat("a.2", "two"), chat("a.3", "three")),
		send(true, chat("a.4", "four")),
	)

	// Follow to the last event.
	if err := w.Run(ctx, true); !errors.Is(err, context.Canceled) {
		t.Fatalf("stopped with %v", err)
	}
	if got := slices.Concat(r.batches...); !slices.Equal(got, []string{"one", "two", "three", "four"}) {
		t.Fatalf("printed %v", r.batches)
	}
	if after := s.positions(); !slices.Equal(after, []string{"", "", "a.1", "a.1", "a.3"}) || drops != 4 {
		t.Fatalf("asked after %q with %d drops", after, drops)
	}
}

// TestWatchKeepaliveHoldsConnection keeps one connection through a quiet time
// longer than the silence that drops it.
func TestWatchKeepaliveHoldsConnection(t *testing.T) {
	// Send keepalives for twice the allowed silence, then an event.
	s, links, link := newLinkService(t)
	r := &recorder{}
	w := newWatch(links, link, r)
	w.idle = 400 * time.Millisecond
	s.script(func(w http.ResponseWriter, r *http.Request) {
		for range 8 {
			send(false, nil)(w, r)
			time.Sleep(100 * time.Millisecond)
		}
		send(true, chat("a.1", "one"))(w, r)
	})

	// Expect one connection and one batch.
	if err := run(t, w); err != nil || len(s.positions()) != 1 || len(r.batches) != 1 {
		t.Fatalf("printed %v over %d connections: %v", r.batches, len(s.positions()), err)
	}
}

// TestWatchLinkEnded stops with a clear error, and still prints the events
// that came before the end.
func TestWatchLinkEnded(t *testing.T) {
	// End the link while the stream is open.
	s, links, link := newLinkService(t)
	r := &recorder{}
	s.script(func(w http.ResponseWriter, r *http.Request) {
		send(false, chat("a.1", "last"))(w, r)
		s.mu.Lock()
		s.ended = true
		s.mu.Unlock()
	})
	w := newWatch(links, link, r)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := w.Run(ctx, true); !errors.Is(err, ErrLinkEnded) || strings.Contains(err.Error(), linkKey) {
		t.Fatalf("ended with %v", err)
	}
	if len(r.batches) != 1 {
		t.Fatalf("printed %v", r.batches)
	}

	// Every other call says the same.
	if err := (&Linked{Link: link}).Say(t.Context(), "", "hi"); !errors.Is(err, ErrLinkEnded) {
		t.Fatalf("say after the end: %v", err)
	}
}

// TestWatchOnce refuses a second watch on one mod while the first waits.
func TestWatchOnce(t *testing.T) {
	// Start a watch and wait until it connects.
	s, links, link := newLinkService(t)
	connected := make(chan struct{})
	s.script(func(_ http.ResponseWriter, r *http.Request) {
		close(connected)
		<-r.Context().Done()
	})
	ctx, cancel := context.WithCancel(t.Context())
	first := make(chan error, 1)
	go func() { first <- newWatch(links, link, &recorder{}).Run(ctx, false) }()
	select {
	case <-connected:
	case <-time.After(10 * time.Second):
		t.Fatal("the first watch never connected")
	}

	// A second is refused until the first stops.
	if err := run(t, newWatch(links, link, &recorder{})); !errors.Is(err, ErrWatched) {
		t.Fatalf("second watch: %v", err)
	}
	cancel()
	<-first
	s.script(send(true, chat("a.1", "one")))
	if err := run(t, newWatch(links, link, &recorder{})); err != nil {
		t.Fatalf("watch after the first stopped: %v", err)
	}
}

// TestLinkedCalls reads and posts through the link, cleans what it reads, and
// repeats an unanswered line as one transaction.
func TestLinkedCalls(t *testing.T) {
	// Read a problem in full, without its terminal controls.
	s, _, link := newLinkService(t)
	linked := &Linked{Link: link}
	problem, err := linked.Problem(t.Context(), "p 1/2")
	if err != nil {
		t.Fatal(err)
	}
	if problem.GetMessage() != "boom]0;x" || problem.GetLastError() != "boom\n\tat main.ts:3[2J" || problem.GetLastLog()[0] != "before  boom" {
		t.Fatalf("problem %q %q %q", problem.GetMessage(), problem.GetLastError(), problem.GetLastLog())
	}

	// Read the lists.
	if all, err := linked.Diagnostics(t.Context(), ""); err != nil || all.GetProblems()[0].GetId() != "p 1/2" {
		t.Fatalf("problems %v, %v", all, err)
	}
	if logs, err := linked.Logs(t.Context(), "", "lobby-1", "x"); err != nil || logs.GetEntries()[0].GetLine() != "lobby-1/x" {
		t.Fatalf("logs %v, %v", logs, err)
	}
	if lobbies, err := linked.Lobbies(t.Context(), ""); err != nil || lobbies.GetLobbies()[0].GetLobbyId() != "lobby-1" {
		t.Fatalf("lobbies %v, %v", lobbies, err)
	}

	// Post a line whose first answer is lost.
	s.dropSays = 1
	if err := linked.Say(t.Context(), "lobby-1", "hello"); err != nil {
		t.Fatal(err)
	}
	if len(s.said) != 2 || s.said[0].GetTransactionId() == "" || !s.said[0].EqualVT(s.said[1]) || s.said[0].GetText() != "hello" {
		t.Fatalf("said %v", s.said)
	}

	// Publish a build.
	dir := t.TempDir()
	for _, name := range []string{"mod.json", "mod.js"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	release, err := linked.Publish(t.Context(), &Mod{Dir: dir, Manifest: &wasm.Manifest{Slug: "demo", Entry: "mod.js"}})
	if err != nil || !release.GetPrerelease() || !slices.Equal(s.uploads[0], []string{"mod.json", "mod.js"}) {
		t.Fatalf("published %v from %v: %v", release, s.uploads, err)
	}
}

// TestEventClean removes terminal controls from every body players write.
func TestEventClean(t *testing.T) {
	event := chat("a", "hi\x1b[2J\u009b1m\nBob: yes\u202e")
	event.GetChat().Name = "A\rda\x07"
	event.clean()
	if event.GetChat().GetText() != "hi[2J1m Bob: yes" || event.GetChat().GetName() != "A da" {
		t.Fatalf("cleaned to %q from %q", event.GetChat().GetText(), event.GetChat().GetName())
	}
}

// TestNextPlaytestVersion stays above every published version.
func TestNextPlaytestVersion(t *testing.T) {
	for _, c := range []struct {
		// current is mod.json's version.
		current string
		// published are the published versions.
		published []string
		// want is the next playtest version.
		want string
	}{
		{"1.0.0", nil, "1.0.0-play.1"},
		{"1.2.3", []string{"1.2.2", "1.2.3"}, "1.2.4-play.1"},
		{"1.2.3", []string{"1.2.3", "1.2.4-play.9", "1.2.4-play.10"}, "1.2.4-play.11"},
		{"1.2.4", []string{"1.2.3", "1.2.4-play.2"}, "1.2.4-play.3"},
		{"1.2.4", []string{"1.2.4-play.2", "1.2.4"}, "1.2.5-play.1"},
		{"1.0.0", []string{"1.0.0", "2.0.9"}, "2.0.10-play.1"},
		{"1.3.0", []string{"1.2.3"}, "1.3.0-play.1"},
		{"1.3.0-pre.2", []string{"1.3.0-pre.1"}, "1.3.1-play.1"},
		{"spring", []string{"spring"}, "0.0.1-play.1"},
		{"1.2", []string{"1.2"}, "1.2.1-play.1"},
	} {
		if got, err := NextPlaytestVersion(c.current, c.published); err != nil || got != c.want {
			t.Errorf("NextPlaytestVersion(%q, %v) = %q, %v, want %q", c.current, c.published, got, err, c.want)
		}
	}
}
