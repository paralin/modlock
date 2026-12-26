package publish

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"io"
	"strings"
	"testing"
)

// TestWatchRefusesOrigin ends a watch whose link would send its key in the
// clear, without sending it.
func TestWatchRefusesOrigin(t *testing.T) {
	links := &Links{Dir: t.TempDir()}
	w := newWatch(links, &Link{Origin: "http://example.com", Key: linkKey, Slug: "demo"}, &recorder{})
	if err := run(t, w); err == nil || !strings.Contains(err.Error(), "must use https") {
		t.Errorf("got %v, want https", err)
	}
}

// TestSayCanceled stops sending a line once its context ends.
func TestSayCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	linked := &Linked{Link: &Link{Origin: "http://127.0.0.1:1", Key: linkKey, Slug: "demo"}}
	if err := linked.Say(ctx, "", "hello"); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v, want canceled", err)
	}
}

// TestCallRefuses reports each answer the command line cannot use, and never
// follows a redirect, which would carry the key to another address.
func TestCallRefuses(t *testing.T) {
	// Redirects would lead here.
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("the key left its service")
	}))
	defer other.Close()

	// Answer each path in its own way.
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case linkLobbiesPath:
			http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
		case linkProblemsPath:
			_, _ = io.CopyN(w, zeros{}, maxResponseBytes+1)
		case linkLogsPath:
			_, _ = w.Write([]byte{0xff})
		default:
			w.WriteHeader(http.StatusTeapot)
		}
	}))
	defer service.Close()
	linked := &Linked{Link: &Link{Origin: service.URL, Key: linkKey, Slug: "demo"}}
	_, lobbies := linked.Lobbies(t.Context(), "")
	_, problems := linked.Diagnostics(t.Context(), "")
	_, logs := linked.Logs(t.Context(), "", "", "")
	_, versions := linked.Versions(t.Context())
	for want, err := range map[string]error{
		"answered 307 Temporary Redirect": lobbies,
		"is larger than 1 MiB":            problems,
		"decode the answer from":          logs,
		"answered 418 I'm a teapot":       versions,
	} {
		if !says(err, want) {
			t.Errorf("got %v, want %q", err, want)
		}
	}
}

// zeros reads as zeros without end.
type zeros struct{}

// Read fills data with zeros.
func (zeros) Read(data []byte) (int, error) {
	clear(data)
	return len(data), nil
}

// TestVersions lists the published versions, which the next playtest counts
// past.
func TestVersions(t *testing.T) {
	s, _, link := newLinkService(t)
	s.versions = []string{"1.0.0", "1.0.1-play.2"}
	published, err := (&Linked{Link: link}).Versions(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if next, err := NextPlaytestVersion("1.0.1", published); err != nil || next != "1.0.1-play.3" {
		t.Errorf("after %v comes %q, %v; want 1.0.1-play.3", published, next, err)
	}

	// A version too large to count past has no next one.
	if next, err := NextPlaytestVersion("1.0.0", []string{"1.0.9223372036854775808"}); err == nil {
		t.Errorf("counted to %q past the largest version", next)
	}
}

// TestRedeemRefuses saves nothing for an answer that makes no link: one
// without a key, one whose slug would name a file elsewhere, and one from a
// service that is not private.
func TestRedeemRefuses(t *testing.T) {
	links := &Links{Dir: t.TempDir()}
	for want, answer := range map[string]*LinkKey{
		"answered without a key": {Slug: "demo"},
		"read the link":          {Key: linkKey, Slug: "../demo"},
	} {
		service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			data, _ := answer.MarshalVT()
			_, _ = w.Write(data)
		}))
		if link, err := links.Redeem(t.Context(), service.URL, linkCode); link != nil || !says(err, want) {
			t.Errorf("got %v, %v; want %q", link, err, want)
		}
		service.Close()
	}
	if _, err := links.Redeem(t.Context(), "http://example.com", linkCode); !says(err, "must use https") {
		t.Errorf("got %v, want https", err)
	}

	// Nothing was linked.
	if slugs, err := links.Slugs(); err != nil || len(slugs) != 0 {
		t.Errorf("linked %v, %v", slugs, err)
	}
	if slugs, err := (&Links{Dir: links.Dir + "/missing"}).Slugs(); err != nil || len(slugs) != 0 {
		t.Errorf("a missing directory links %v, %v", slugs, err)
	}
	if link, err := links.Open("demo"); link != nil || err != nil {
		t.Errorf("opened %v, %v; want none", link, err)
	}
}
