package published

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/cmd/modlock/internal/output/outputtest"
	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/publish"
	"github.com/paralin/modlock/src/wasm"
)

// playtestService answers the routes of one mod's playtest link.
type playtestService struct {
	// t is the test, which fails on a request that cannot be answered.
	t *testing.T
	// uploaded holds the manifest each upload carried, in order.
	uploaded []*wasm.Manifest
}

// ServeHTTP answers one request, refusing one without the link's key.
func (s *playtestService) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Only trading the code needs no key.
	if r.URL.Path != "/api/link/redeem" && r.Header.Get("Authorization") != "Bearer secret-key" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	// Answer the route.
	switch r.URL.Path {
	case "/api/link/redeem":
		reply(s.t, w, &publish.LinkKey{Key: "secret-key", Slug: "demo", ModName: "Demo", Repository: "https://example.com/demo.git"})
	case "/api/link/releases":
		releases := &publish.Releases{Releases: []*publish.Release{{Version: "0.1.0"}}}
		for _, manifest := range s.uploaded {
			releases.Releases = append(releases.Releases, &publish.Release{Version: manifest.GetVersion()})
		}
		reply(s.t, w, releases)
	case "/api/link/publish":
		manifest := readUpload(s.t, r.Body)
		s.uploaded = append(s.uploaded, manifest)
		reply(s.t, w, &publish.Release{Slug: manifest.GetSlug(), Version: manifest.GetVersion(), Prerelease: true, ReviewState: publish.ReviewState_REVIEW_STATE_APPROVED})
	case "/api/link/problems":
		reply(s.t, w, &publish.DiagnosticsResponse{Problems: []*publish.Problem{{Id: "p1", Message: "boom"}}})
	case "/api/link/problems/p1":
		reply(s.t, w, &publish.Problem{Id: "p1", Message: "boom", LastLog: []string{"before boom"}})
	case "/api/link/events":
		s.stream(w, r)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// stream sends one chat event, then nothing until the client leaves.
func (s *playtestService) stream(w http.ResponseWriter, r *http.Request) {
	event := &publish.PlaytestEvent{Position: "a.1", LobbyId: "lobby-1", Body: &publish.PlaytestEvent_Chat{
		Chat: &publish.PlaytestChat{SteamId: 76561198000000001, Name: "Ada", Text: "higher jumps\x1b[2J"},
	}}
	data, err := event.MarshalVT()
	if err != nil {
		s.t.Error(err)
	}
	_, _ = w.Write(append(binary.LittleEndian.AppendUint32(nil, uint32(len(data))), data...))
	_ = http.NewResponseController(w).Flush()
	<-r.Context().Done()
}

// reply answers a request with message.
func reply(t *testing.T, w http.ResponseWriter, message interface{ MarshalVT() ([]byte, error) }) {
	data, err := message.MarshalVT()
	if err != nil {
		t.Error(err)
	}
	_, _ = w.Write(data)
}

// useDemo starts a mod in a fresh account and makes its project the working
// directory. The mod's language needs no compiler.
func useDemo(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("AppData", filepath.Join(home, "AppData"))
	dir := filepath.Join(home, "demo")
	if _, err := project.New(t.Context(), dir, "Demo", wasm.Manifest_LANGUAGE_LUAU, "dev", io.Discard); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
}

// modlock runs a command about a published mod as the command line does, and
// returns what it printed.
func modlock(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var failed error
	printed, _ := outputtest.Capture(t, func() (string, error) {
		out := &output.Printer{Version: "dev"}
		app := &cli.App{
			Name:   "modlock",
			Flags:  []cli.Flag{&cli.BoolFlag{Name: "json"}},
			Before: func(c *cli.Context) error { out.JSON = c.Bool("json"); return nil },
			Commands: []*cli.Command{
				LinkCommand(out), PublishCommand(out), SayCommand(out), WatchCommand(out), ProblemCommand(),
				ProblemsCommand(), PerfCommand(), LobbiesCommand(), LogsCommand(),
			},
		}
		failed = app.RunContext(t.Context(), append([]string{"modlock"}, args...))
		return "", nil
	})
	if strings.Contains(printed, "secret-key") {
		t.Errorf("modlock %v printed the key", args)
	}
	return printed, failed
}

// printed runs a command that must work and returns what it printed.
func printed(t *testing.T, args ...string) string {
	t.Helper()
	text, err := modlock(t, args...)
	if err != nil {
		t.Fatalf("modlock %v: %v", args, err)
	}
	return text
}

// refused checks that a command fails and says want.
func refused(t *testing.T, want string, args ...string) {
	t.Helper()
	if _, err := modlock(t, args...); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("modlock %v returned %v, want %q", args, err, want)
	}
}

// linkDemo links the demo mod to a new service and returns it.
func linkDemo(t *testing.T) *playtestService {
	t.Helper()
	service := &playtestService{t: t}
	server := httptest.NewServer(service)
	t.Cleanup(server.Close)
	useDemo(t)
	if text := printed(t, "link", "--origin", server.URL, "code"); text != "linked to Demo (demo)\nsource: https://example.com/demo.git\n" {
		t.Fatalf("link printed %q", text)
	}
	return service
}

// TestPlaytestPublish publishes a playtest version of a linked mod twice: the
// versions climb, and mod.json keeps its own.
func TestPlaytestPublish(t *testing.T) {
	// Publish twice.
	service := linkDemo(t)
	source, err := os.ReadFile("mod.json")
	if err != nil {
		t.Fatal(err)
	}
	printed(t, "publish", "--playtest")
	printed(t, "publish", "--playtest")

	// Compare the versions and the project.
	var versions []string
	for _, manifest := range service.uploaded {
		versions = append(versions, manifest.GetVersion())
	}
	if !slices.Equal(versions, []string{"0.1.1-play.1", "0.1.1-play.2"}) {
		t.Fatalf("published %v", versions)
	}
	if after, err := os.ReadFile("mod.json"); err != nil || !bytes.Equal(after, source) {
		t.Fatalf("publishing changed mod.json to %s: %v", after, err)
	}
}

// TestPlaytestProblems reads a linked mod's problems without a sign-in, then
// one in full.
func TestPlaytestProblems(t *testing.T) {
	linkDemo(t)
	if text := printed(t, "problems"); !strings.Contains(text, "problem: boom\nid: p1\n") {
		t.Errorf("problems printed %q", text)
	}
	if text := printed(t, "problem", "p1"); !strings.Contains(text, "  before boom\n") {
		t.Errorf("problem printed %q", text)
	}
	if text := printed(t, "--json", "problem", "p1"); !strings.Contains(text, `"id": "p1"`) {
		t.Errorf("problem printed %q for a program", text)
	}
	refused(t, "pass the problem's id", "problem")
}

// TestPlaytestWatch waits for an event as a person, prints it again, and waits
// as a program.
func TestPlaytestWatch(t *testing.T) {
	linkDemo(t)
	if text := printed(t, "watch", "--again"); text != "no saved events to print again\n" {
		t.Fatalf("watch --again printed %q before any event", text)
	}
	for _, args := range [][]string{{"watch"}, {"watch", "--again"}} {
		if text := printed(t, args...); text != "00:00:00Z [lobby-1] chat from 76561198000000001 (Ada): higher jumps[2J\n" {
			t.Fatalf("modlock %v printed %q", args, text)
		}
	}
	if text := printed(t, "--json", "watch"); !strings.HasPrefix(text, `{"playtest":{`) || strings.Count(text, "\n") != 1 {
		t.Fatalf("watch printed %q", text)
	}
	refused(t, "choose --again or --follow", "watch", "--again", "--follow")
}

// TestChooseLink takes the mod named, the one whose project is here, or the
// only one linked, and asks when that leaves several.
func TestChooseLink(t *testing.T) {
	// Nothing is linked yet, inside a project or out of one.
	useDemo(t)
	refused(t, "demo is not linked; run modlock link CODE", "watch")
	refused(t, "pass the code from the mod's page", "link")
	t.Chdir(t.TempDir())
	refused(t, "no mod is linked; run modlock link CODE", "watch")

	// Save links to two mods.
	links, err := playtestLinks()
	if err != nil {
		t.Fatal(err)
	}
	choose := func(slug, want string) {
		t.Helper()
		if _, link, err := chooseLink(slug); err != nil || link.GetSlug() != want {
			t.Errorf("%q chose %v, %v, want %s", slug, link, err, want)
		}
	}
	for i, slug := range []string{"arena", "drills"} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			reply(t, w, &publish.LinkKey{Key: "secret-key", Slug: slug, ModName: slug})
		}))
		if _, err := links.Redeem(t.Context(), server.URL, "code"); err != nil {
			t.Fatal(err)
		}
		server.Close()
		if i == 0 {
			choose("", "arena")
		}
	}

	// Choose between them.
	choose("drills", "drills")
	refused(t, "several mods are linked; choose one with --mod: arena, drills", "watch")
	if err := os.WriteFile("mod.json", []byte(`{"slug":"arena"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	choose("", "arena")
}

// TestSay needs something to say, and joins its words into one line.
func TestSay(t *testing.T) {
	// Keep what is said in the lobby.
	said := &publish.PlaytestSay{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/link/redeem" {
			reply(t, w, &publish.LinkKey{Key: "secret-key", Slug: "demo", ModName: "Demo"})
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil || said.UnmarshalVT(body) != nil {
			t.Errorf("read what was said: %v", err)
		}
		reply(t, w, &publish.PlaytestSaid{})
	}))
	defer server.Close()
	useDemo(t)
	printed(t, "link", "--origin", server.URL, "code")

	// Say a line of several words.
	refused(t, "pass the text to say", "say", " ")
	if text := printed(t, "say", "--lobby", "lobby-1", "higher", "jumps"); text != "said it in the lobby\n" {
		t.Errorf("say printed %q", text)
	}
	if said.GetLobbyId() != "lobby-1" || said.GetText() != "higher jumps" {
		t.Errorf("the lobby got %v", said)
	}
}

// readUpload returns the manifest in an uploaded archive.
func readUpload(t *testing.T, body io.Reader) *wasm.Manifest {
	// Open the archive.
	t.Helper()
	compressed, err := gzip.NewReader(body)
	if err != nil {
		t.Error(err)
		return nil
	}
	archive := tar.NewReader(compressed)

	// Read up to the manifest.
	for {
		header, err := archive.Next()
		if err != nil {
			t.Error(err)
			return nil
		}
		if header.Name != "mod.json" {
			continue
		}
		data, err := io.ReadAll(archive)
		manifest := &wasm.Manifest{}
		if err != nil || manifest.UnmarshalJSON(data) != nil {
			t.Errorf("read the uploaded mod.json: %v", err)
		}
		return manifest
	}
}
