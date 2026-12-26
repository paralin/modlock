package main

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
	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/publish"
	"github.com/paralin/modlock/src/wasm"
)

// TestPlaytestCommands links a new mod, publishes a playtest version of it
// that leaves mod.json alone, reads its problems without a sign-in and waits
// for its events.
func TestPlaytestCommands(t *testing.T) {
	// Serve the link routes and keep the manifest each upload carried.
	var uploaded []*wasm.Manifest
	reply := func(w http.ResponseWriter, message interface{ MarshalVT() ([]byte, error) }) []byte {
		data, err := message.MarshalVT()
		if err != nil {
			t.Error(err)
		}
		if w != nil {
			_, _ = w.Write(data)
		}
		return data
	}
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/link/redeem" && r.Header.Get("Authorization") != "Bearer secret-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/link/redeem":
			reply(w, &publish.LinkKey{Key: "secret-key", Slug: "demo", ModName: "Demo", Repository: "https://example.com/demo.git"})
		case "/api/link/releases":
			releases := &publish.Releases{Releases: []*publish.Release{{Version: "0.1.0"}}}
			for _, manifest := range uploaded {
				releases.Releases = append(releases.Releases, &publish.Release{Version: manifest.GetVersion()})
			}
			reply(w, releases)
		case "/api/link/publish":
			manifest := readUpload(t, r.Body)
			uploaded = append(uploaded, manifest)
			reply(w, &publish.Release{Slug: manifest.GetSlug(), Version: manifest.GetVersion(), Prerelease: true, ReviewState: publish.ReviewState_REVIEW_STATE_APPROVED})
		case "/api/link/problems":
			reply(w, &publish.DiagnosticsResponse{Problems: []*publish.Problem{{Id: "p1", Message: "boom"}}})
		case "/api/link/problems/p1":
			reply(w, &publish.Problem{Id: "p1", Message: "boom", LastLog: []string{"before boom"}})
		case "/api/link/events":
			data := reply(nil, &publish.PlaytestEvent{Position: "a.1", LobbyId: "lobby-1", Body: &publish.PlaytestEvent_Chat{
				Chat: &publish.PlaytestChat{SteamId: 76561198000000001, Name: "Ada", Text: "higher jumps\x1b[2J"},
			}})
			_, _ = w.Write(append(binary.LittleEndian.AppendUint32(nil, uint32(len(data))), data...))
			_ = http.NewResponseController(w).Flush()
			<-r.Context().Done()
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer service.Close()

	// Start a mod whose language needs no compiler, in a fresh account.
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("AppData", filepath.Join(home, "AppData"))
	dir := filepath.Join(home, "demo")
	if _, err := project.New(t.Context(), dir, "Demo", wasm.Manifest_LANGUAGE_LUAU, "dev", io.Discard); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	source, err := os.ReadFile("mod.json")
	if err != nil {
		t.Fatal(err)
	}

	// Run each command as the command line does, keeping what it printed.
	modlock := func(args ...string) string {
		t.Helper()
		var buffer bytes.Buffer
		out := &printer{stdout: &buffer, stderr: io.Discard}
		app := &cli.App{
			Name:   "modlock",
			Flags:  []cli.Flag{&cli.BoolFlag{Name: "json"}},
			Before: func(c *cli.Context) error { out.json = c.Bool("json"); return nil },
			Commands: []*cli.Command{
				linkCommand(out), publishCommand(out), problemsCommand(out), problemCommand(out), watchCommand(out),
			},
		}
		if err := app.RunContext(t.Context(), append([]string{"modlock"}, args...)); err != nil {
			t.Fatal(err)
		}
		printed := buffer.String()
		if strings.Contains(printed, "secret-key") {
			t.Errorf("modlock %v printed the key", args)
		}
		return printed
	}
	if printed := modlock("link", "--origin", service.URL, "code"); printed != "linked to Demo (demo)\nsource: https://example.com/demo.git\n" {
		t.Fatalf("link printed %q", printed)
	}

	// Publish twice: the versions climb and mod.json keeps its own.
	modlock("publish", "--playtest")
	modlock("publish", "--playtest")
	var versions []string
	for _, manifest := range uploaded {
		versions = append(versions, manifest.GetVersion())
	}
	if !slices.Equal(versions, []string{"0.1.1-play.1", "0.1.1-play.2"}) {
		t.Fatalf("published %v", versions)
	}
	if after, err := os.ReadFile("mod.json"); err != nil || !bytes.Equal(after, source) {
		t.Fatalf("publishing changed mod.json to %s: %v", after, err)
	}

	// Read the problems through the link, then one in full.
	if printed := modlock("problems"); !strings.Contains(printed, "problem: boom\nid: p1\n") {
		t.Fatalf("problems printed %q", printed)
	}
	if printed := modlock("problem", "p1"); !strings.Contains(printed, "  before boom\n") {
		t.Fatalf("problem printed %q", printed)
	}

	// Wait for an event as a person, print it again, and wait as a program.
	if printed := modlock("watch", "--again"); printed != "no saved events to print again\n" {
		t.Fatalf("watch --again printed %q before any event", printed)
	}
	for _, args := range [][]string{{"watch"}, {"watch", "--again"}} {
		if printed := modlock(args...); printed != "00:00:00Z [lobby-1] chat from 76561198000000001 (Ada): higher jumps[2J\n" {
			t.Fatalf("modlock %v printed %q", args, printed)
		}
	}
	if printed := modlock("--json", "watch"); !strings.HasPrefix(printed, `{"playtest":{`) || strings.Count(printed, "\n") != 1 {
		t.Fatalf("watch printed %q", printed)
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

// TestSigningInAndOut signs in only to a service that keeps the session
// private, and signs out whether or not there is a sign-in.
func TestSigningInAndOut(t *testing.T) {
	// Save a sign-in in an account of the test's own.
	keepConfig(t)
	path, err := hyperlineSessionFile()
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path, "{}")

	// Refuse a service that would send the session in the clear.
	if _, err := modlock(t, "login", "--origin", "http://example.com"); err == nil {
		t.Error("signed in over plain http")
	}

	// Sign out twice.
	for range 2 {
		if text := printed(t, "logout"); text != "signed out\n" {
			t.Errorf("logout printed %q", text)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("the sign-in is still there: %v", err)
		}
	}
}
