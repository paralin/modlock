package published

import (
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/cmd/modlock/internal/output/outputtest"
	"github.com/paralin/modlock/publish"
	"github.com/paralin/modlock/src/wasm"
)

// TestCheckRuntime checks that publish refuses a RUNTIME_WASM mod built for
// QuickJS unless the fallback is allowed, and passes every other build.
func TestCheckRuntime(t *testing.T) {
	wasmRuntime, quickjs := wasm.Manifest_RUNTIME_WASM, wasm.Manifest_RUNTIME_QUICKJS
	cases := []struct {
		name          string
		asked, built  wasm.Manifest_Runtime
		allowFallback bool
		refused       bool
	}{
		{"compiled", wasmRuntime, wasmRuntime, false, false},
		{"fell back", wasmRuntime, quickjs, false, true},
		{"fell back, allowed", wasmRuntime, quickjs, true, false},
		{"asks for QuickJS", quickjs, quickjs, false, false},
		{"asks for nothing", wasm.Manifest_RUNTIME_UNKNOWN, quickjs, false, false},
	}
	for _, c := range cases {
		err := checkRuntime(c.asked, c.built, c.allowFallback)
		if (err != nil) != c.refused {
			t.Errorf("%s: checkRuntime returned %v, want refused %v", c.name, err, c.refused)
		}
	}
}

// TestGivenSession checks that --session-file - reads standard input, and that
// an error never repeats what it read.
func TestGivenSession(t *testing.T) {
	session, err := givenSession("-", strings.NewReader(`{"origin":"https://example.com","token":"secret","expiresAt":"5"}`))
	if err != nil || session.GetToken() != "secret" || session.GetExpiresAt() != 5 {
		t.Fatalf("standard input gave %v: %v", session, err)
	}
	if session, err := givenSession("", nil); session != nil || err != nil {
		t.Errorf("no flag gave %v: %v", session, err)
	}
	for _, input := range []string{"", "{}", `{"token":"secret"`} {
		if _, err := givenSession("-", strings.NewReader(input)); err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("%q gave %v, want an error without its content", input, err)
		}
	}
}

// TestPublishHyperlineNamesThePage checks that an upload prints the address of
// the mod's page, on the service it was published to, and the service's
// warnings about the release.
func TestPublishHyperlineNamesThePage(t *testing.T) {
	// Serve a store that holds each release for review.
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reply(t, w, &publish.Release{Slug: "zombie-tag", Version: "1.0.0", Warnings: []string{"Rebuild it."}})
	}))
	defer service.Close()

	// Publish a small build with a given sign-in.
	dir := t.TempDir()
	for name, content := range map[string]string{"mod.json": "{}", "mod.wasm": "module"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	flags := flag.NewFlagSet("publish", flag.ContinueOnError)
	flags.String("origin", service.URL, "")
	mod := &publish.Mod{Dir: dir, Manifest: &wasm.Manifest{Slug: "zombie-tag", Version: "1.0.0", Entry: "mod.wasm"}}
	session := &publish.Session{Origin: service.URL, Token: "given", ExpiresAt: time.Now().Add(time.Hour).UnixMilli()}
	printed, _ := outputtest.Capture(t, func() (string, error) {
		return "", publishHyperline(cli.NewContext(nil, flags, nil), &output.Printer{}, mod, "zombie-tag 1.0.0", session)
	})

	// The page's address is among what it printed.
	if want := service.URL + "/creators/mods/zombie-tag"; !strings.Contains(printed, want) {
		t.Errorf("printed %q, want %s", printed, want)
	}
	if want := "warning: Rebuild it."; !strings.Contains(printed, want) {
		t.Errorf("printed %q, want %s", printed, want)
	}
}

// TestPublishHyperlineReportsTheReview says what each answer of the service
// means for the mod's players, and fails when the mod did not go where it was
// meant to.
func TestPublishHyperlineReportsTheReview(t *testing.T) {
	// Answer the next upload with release, given a sign-in.
	var release *publish.Release
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { reply(t, w, release) }))
	defer service.Close()
	dir := t.TempDir()
	for name, content := range map[string]string{"mod.json": "{}", "mod.wasm": "module"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	flags := flag.NewFlagSet("publish", flag.ContinueOnError)
	flags.String("origin", service.URL, "")
	session := &publish.Session{Origin: service.URL, Token: "given", ExpiresAt: time.Now().Add(time.Hour).UnixMilli()}

	// Publish a release and a prerelease to each answer.
	for _, test := range []struct {
		name       string
		prerelease bool
		answer     publish.Release
		printed    string
		refused    string
	}{
		{name: "approved", answer: publish.Release{ReviewState: publish.ReviewState_REVIEW_STATE_APPROVED},
			printed: "players can install it now"},
		{name: "for servers", answer: publish.Release{ReviewState: publish.ReviewState_REVIEW_STATE_APPROVED_FOR_SERVERS},
			printed: "it plays on hyperline.gg's game servers now"},
		{name: "waiting", printed: "it appears once a reviewer approves it"},
		{name: "rejected", answer: publish.Release{ReviewState: publish.ReviewState_REVIEW_STATE_REJECTED, ReviewNote: "it crashes"},
			refused: "arena 1.0.0 was rejected: it crashes"},
		{name: "prerelease", prerelease: true, answer: publish.Release{Prerelease: true, ReviewState: publish.ReviewState_REVIEW_STATE_APPROVED},
			printed: "published arena 1.0.0 as the prerelease"},
		{name: "prerelease on an old service", prerelease: true, answer: publish.Release{ReviewState: publish.ReviewState_REVIEW_STATE_APPROVED},
			refused: "arena 1.0.0 was published as a release"},
	} {
		release = &test.answer
		mod := &publish.Mod{Dir: dir, Manifest: &wasm.Manifest{Slug: "arena", Version: "1.0.0", Entry: "mod.wasm"}, Prerelease: test.prerelease}
		var err error
		text, _ := outputtest.Capture(t, func() (string, error) {
			err = publishHyperline(cli.NewContext(nil, flags, nil), &output.Printer{}, mod, modName(mod.Manifest), session)
			return "", nil
		})
		if !strings.Contains(text, test.printed) {
			t.Errorf("%s: printed %q, want %q", test.name, text, test.printed)
		}
		if test.refused == "" && err != nil || test.refused != "" && (err == nil || !strings.Contains(err.Error(), test.refused)) {
			t.Errorf("%s: returned %v, want %q", test.name, err, test.refused)
		}
	}
}

// TestPublishUploadsARelease builds the project here and uploads it with the
// sign-in in a file.
func TestPublishUploadsARelease(t *testing.T) {
	// Keep what is uploaded.
	var uploaded *wasm.Manifest
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer given" || r.URL.Query().Get("notes") != "first" {
			t.Errorf("the service got %s with %q", r.URL, r.Header.Get("Authorization"))
		}
		uploaded = readUpload(t, r.Body)
		reply(t, w, &publish.Release{ReviewState: publish.ReviewState_REVIEW_STATE_APPROVED})
	}))
	defer service.Close()
	useDemo(t)
	data, err := (&publish.Session{Origin: service.URL, Token: "given", ExpiresAt: time.Now().Add(time.Hour).UnixMilli()}).MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("../session.json", data, 0o600); err != nil {
		t.Fatal(err)
	}

	// Publish the project.
	text := printed(t, "publish", "--origin", service.URL, "--session-file", "../session.json", "--notes", "first")
	if !strings.HasSuffix(text, "published demo 0.1.0; players can install it now\n") {
		t.Errorf("publish printed %q", text)
	}
	if uploaded.GetSlug() != "demo" || uploaded.GetVersion() != "0.1.0" {
		t.Errorf("uploaded %v", uploaded)
	}

	// Prereleases and unknown places are refused before anything is sent.
	uploaded = nil
	refused(t, "--prerelease publishes to hyperline only", "publish", "--prerelease", "--to", "archive")
	refused(t, `--to names "nosuch"; choose hyperline, archive or github`, "publish", "--to", "nosuch")
	if uploaded != nil {
		t.Errorf("a refused publish uploaded %v", uploaded)
	}
}

// TestPublishRefusesBeforeItBuilds rejects a request it can already tell is
// wrong, with no project to build.
func TestPublishRefusesBeforeItBuilds(t *testing.T) {
	useDemo(t)
	refused(t, "leave out --session-file", "publish", "--playtest", "--session-file", "session.json")
	refused(t, "--playtest publishes to hyperline only", "publish", "--playtest", "--to", "github")
	refused(t, "demo is not linked", "publish", "--playtest")
	refused(t, "read the sign-in", "publish", "--session-file", "missing.json")
	refused(t, "read mod.json", "publish", "missing")
	if _, err := os.Stat("build"); !os.IsNotExist(err) {
		t.Errorf("a refused publish built the project: %v", err)
	}
}
