package server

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

	"github.com/paralin/modlock/cmd/modlock/internal/account"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/cmd/modlock/internal/output/outputtest"
	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/publish"
	"github.com/paralin/modlock/src/host_app/control"
)

// writeProject writes manifest as the mod.json of a new project and of its
// build, and returns both directories.
func writeProject(t *testing.T, manifest string) (dir, build string) {
	t.Helper()
	dir = t.TempDir()
	build = filepath.Join(dir, project.BuildDir)
	if err := os.MkdirAll(build, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, each := range []string{dir, build} {
		if err := os.WriteFile(filepath.Join(each, project.ManifestFile), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir, build
}

// readFixtures returns what the host reads from the file at path.
func readFixtures(t *testing.T, path string) *control.Fixtures {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	fixtures := &control.Fixtures{}
	if err := fixtures.UnmarshalVT(data); err != nil {
		t.Fatal(err)
	}
	return fixtures
}

// drills is a mod that needs one service it has a fixture for, may use
// another, and needs a third.
const drills = `{"slug":"drills","services":[{"name":"example.drills.v1"},` +
	`{"name":"example.ghosts.v1","optional":true},{"name":"example.scores.v1"}]}`

// writeDrills writes the project of drills, and returns its build and the
// fixture.
func writeDrills(t *testing.T) (build, fixture string) {
	t.Helper()
	dir, build := writeProject(t, drills)
	fixture = filepath.Join(dir, "services", "example.drills.v1.json")
	if err := os.MkdirAll(filepath.Dir(fixture), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fixture, []byte(`{"read": { "key": "slide" }, "save": true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	return build, fixture
}

// TestWriteFixtures checks a real-game session hands the host its project's
// fixtures and names who answers each service.
func TestWriteFixtures(t *testing.T) {
	// Write the host's file, keeping what the session prints.
	build, fixture := writeDrills(t)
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
	var got []string
	for _, each := range readFixtures(t, path).GetFixtures() {
		got = append(got, each.GetMod()+" "+each.GetService()+" "+each.GetMethod()+" "+
			string(each.GetPayload())+" "+each.GetSource())
	}
	want := []string{
		"drills example.drills.v1 read {\"key\":\"slide\"} " + fixture,
		"drills example.drills.v1 save true " + fixture,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("fixtures:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestWriteFixturesWithoutAny writes no file for a built mod outside a
// project, which has no fixture.
func TestWriteFixturesWithoutAny(t *testing.T) {
	dir, _ := writeProject(t, drills)
	none, err := writeFixtures(&output.Printer{Brief: true}, []string{dir}, filepath.Join(t.TempDir(), "none.pb"), "", &localPersist{}, &localScores{})
	if err != nil || none != "" {
		t.Fatalf("a mod without fixtures wrote %q, %v", none, err)
	}
}

// TestWriteFixturesForwards forwards every service a mod names to the origin
// given, fixture or not.
func TestWriteFixturesForwards(t *testing.T) {
	// Write the host's file.
	build, _ := writeDrills(t)
	path := filepath.Join(t.TempDir(), "forwarded.pb")
	printed, _ := outputtest.Capture(t, func() (string, error) {
		return writeFixtures(&output.Printer{}, []string{build}, path, "http://127.0.0.1:9", &localPersist{}, &localScores{})
	})

	// It holds forwards alone, and the person reads each.
	fixtures := readFixtures(t, path)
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

// TestForwarderSendsTheSignIn forwards a mod's call to the origin with the
// saved sign-in, and returns the service's answer.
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

	// Save a sign-in to it.
	useConfig(t)
	path, err := account.SessionFile()
	if err != nil {
		t.Fatal(err)
	}
	data, err := (&publish.Session{Origin: service.URL, Token: "given", ExpiresAt: time.Now().Add(time.Hour).UnixMilli()}).MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	// Forward the call.
	answer, err := forwarder(service.URL)
	if err != nil {
		t.Fatal(err)
	}
	reply, err := answer(t.Context(), &control.ServiceCall{Mod: "drills", Service: "example.drills.v1", Method: "read", Payload: []byte("1")})
	if err != nil || string(reply) != "2" {
		t.Errorf("the service answered %q, %v", reply, err)
	}
}
