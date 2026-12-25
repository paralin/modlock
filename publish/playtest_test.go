package publish

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/pkg/errors"
)

// framed returns data after its length, as the service sends an event.
func framed(length int, data []byte) []byte {
	return append(binary.LittleEndian.AppendUint32(nil, uint32(length)), data...)
}

// TestReadEvent tells an event from a keepalive, a stream that dropped, which
// the watch opens again, and one it cannot read, which ends it.
func TestReadEvent(t *testing.T) {
	data, err := chat("a", "hello").MarshalVT()
	if err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		stream     []byte
		text       string
		lost, fail string
	}{
		"event":        {framed(len(data), data), "hello", "", ""},
		"keepalive":    {framed(0, nil), "", "", ""},
		"ended":        {nil, "", "EOF", ""},
		"cut length":   {[]byte{1, 0}, "", "unexpected EOF", ""},
		"cut event":    {framed(len(data), data[:3]), "", "unexpected EOF", ""},
		"no event":     {framed(2, []byte{0xff, 0xff}), "", "", "decode an event"},
		"too large":    {framed(maxResponseBytes+1, nil), "", "", "larger than 1 MiB"},
		"largest size": {framed(maxResponseBytes, nil), "", "EOF", ""},
	} {
		event, lost, err := readEvent(bytes.NewReader(test.stream))
		if event.GetChat().GetText() != test.text || (event != nil) != (test.text != "") {
			t.Errorf("%s: read %v, want %q", name, event, test.text)
		}
		if !says(lost, test.lost) || !says(err, test.fail) {
			t.Errorf("%s: lost %v and failed with %v; want %q and %q", name, lost, err, test.lost, test.fail)
		}
	}
}

// says reports whether err holds text, or is nil when text is empty.
func says(err error, text string) bool {
	if text == "" {
		return err == nil
	}
	return err != nil && strings.Contains(err.Error(), text)
}

// TestConnect tells a service that is restarting, which the watch asks again,
// from one that refuses the link.
func TestConnect(t *testing.T) {
	// Answer each status in turn, with an explanation for one of them.
	for status, test := range map[int]struct{ explain, lost, fail string }{
		http.StatusBadGateway:         {"", "502 Bad Gateway", ""},
		http.StatusTooManyRequests:    {"", "429 Too Many Requests", ""},
		http.StatusRequestTimeout:     {"", "408 Request Timeout", ""},
		http.StatusUnauthorized:       {"", "", ErrLinkEnded.Error()},
		http.StatusForbidden:          {"this mod is paused", "", "this mod is paused"},
		http.StatusNotFound:           {"", "", "answered 404 Not Found"},
		http.StatusPermanentRedirect:  {"", "", "answered 308 Permanent Redirect"},
		http.StatusOK:                 {"", "", ""},
		http.StatusServiceUnavailable: {"", "503 Service Unavailable", ""},
	} {
		service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// The key and the position arrive, and only at this service.
			if r.URL.Path != linkEventsPath || r.Header.Get("Authorization") != "Bearer "+linkKey || r.URL.Query().Get("after") != "p&1" {
				t.Errorf("asked %s with %v", r.URL, r.Header)
			}
			w.Header().Set("Location", "/elsewhere")
			data, _ := (&Error{Message: test.explain}).MarshalVT()
			w.WriteHeader(status)
			_, _ = w.Write(data)
		}))
		w := NewPlaytestWatch(&Links{Dir: t.TempDir()}, &Link{Origin: service.URL, Key: linkKey, Slug: "demo"}, nil, nil)
		body, lost, err := w.connect(t.Context(), "p&1")
		if (body != nil) != (status == http.StatusOK) || !says(lost, test.lost) || !says(err, test.fail) {
			t.Errorf("%d: body %v, lost %v, failed with %v; want %q and %q", status, body != nil, lost, err, test.lost, test.fail)
		}
		if body != nil {
			_ = body.Close()
		}
		service.Close()

		// A service that is gone may come back.
		if body, lost, err := w.connect(t.Context(), ""); body != nil || !says(lost, "reach "+service.URL) || err != nil {
			t.Errorf("a stopped service: body %v, lost %v, failed with %v", body != nil, lost, err)
		}
	}
}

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
