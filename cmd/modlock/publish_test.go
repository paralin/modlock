package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/paralin/modlock/internal/release"
	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/publish"
	"github.com/paralin/modlock/src/wasm"
)

// TestPublishRefusesBeforeItBuilds checks invalid publish flag combinations
// and missing inputs fail before building the project.
func TestPublishRefusesBeforeItBuilds(t *testing.T) {
	keepConfig(t)
	dir := filepath.Join(t.TempDir(), "demo")
	if _, err := project.New(t.Context(), dir, "Demo", wasm.Manifest_LANGUAGE_LUAU, "dev", os.Stderr); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)

	refused(t, "leave out --session-file", "publish", "--playtest", "--session-file", "session.json")
	refused(t, "--playtest publishes to hyperline only", "publish", "--playtest", "--to", "github")
	refused(t, "demo is not linked", "publish", "--playtest")
	refused(t, "read the sign-in", "publish", "--session-file", "missing.json")
	refused(t, "read mod.json", "publish", "missing")
	if _, err := os.Stat("build"); !os.IsNotExist(err) {
		t.Errorf("a refused publish built the project: %v", err)
	}
}

// TestPublishHyperlineReportsTheReview checks that each review state prints
// what became of the release and returns an error only when rejected or when a
// prerelease landed as a release.
func TestPublishHyperlineReportsTheReview(t *testing.T) {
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
		var text bytes.Buffer
		done := &release.Outcome{Slug: "arena", Name: "arena 1.0.0", Release: &test.answer}
		err := describeRelease(&printer{stdout: &text}, "https://service.test", done, test.prerelease)
		if !strings.Contains(text.String(), test.printed) {
			t.Errorf("%s: printed %q, want %q", test.name, text.String(), test.printed)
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
		data, err := (&publish.Release{ReviewState: publish.ReviewState_REVIEW_STATE_APPROVED}).MarshalVT()
		if err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
		_, _ = w.Write(data)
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
	refused(t, "--to names \"nosuch\"; choose hyperline, archive or github", "publish", "--to", "nosuch")
	if uploaded != nil {
		t.Errorf("a refused publish uploaded %v", uploaded)
	}
}

// TestPublishHyperlineNamesThePage checks that publishing through the HTTP
// endpoint prints the mod's page URL on the chosen origin and any warnings the
// service returns.
func TestPublishHyperlineNamesThePage(t *testing.T) {
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		data, err := (&publish.Release{
			Slug:     "demo",
			Version:  "0.1.0",
			Warnings: []string{"Rebuild it."},
		}).MarshalVT()
		if err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
		_, _ = w.Write(data)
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

	text := printed(t, "publish", "--origin", service.URL, "--session-file", "../session.json")
	if want := service.URL + "/creators/mods/demo"; !strings.Contains(text, want) {
		t.Errorf("printed %q, want %s", text, want)
	}
	if want := "warning: Rebuild it."; !strings.Contains(text, want) {
		t.Errorf("printed %q, want %s", text, want)
	}
}
