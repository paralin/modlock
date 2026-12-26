package studio

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/paralin/modlock/internal/report"
)

// TestRenderWait checks that a page that never starts, gives up or goes quiet
// ends the render with its reason, and that an answered job ends it cleanly.
func TestRenderWait(t *testing.T) {
	const soon, never = 20 * time.Millisecond, time.Minute
	answer, err := (&ShotResult{Png: []byte{1}}).MarshalVT()
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name         string
		start, stall time.Duration
		requests     [][3]string
		want         string
	}{
		{"never asks", soon, never, nil, "did not ask for its shots"},
		{"gives up", never, never, [][3]string{{"POST", "/api/render/failed", "no WebGL"}}, "the page failed: no WebGL"},
		{"goes quiet", never, soon, [][3]string{{"GET", "/api/render/job"}}, "stopped answering"},
		{"answers", never, never, [][3]string{{"GET", "/api/render/job"}, {"POST", "/api/render/shot/0", string(answer)}}, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Play the page's requests.
			render := NewRender([]*Shot{{}}, func(int, *ShotResult) error { return nil })
			mux := http.NewServeMux()
			render.routes(mux)
			for _, r := range test.requests {
				mux.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(r[0], r[1], strings.NewReader(r[2])))
			}

			// Expect the render to end with the reason.
			err := render.Wait(t.Context(), test.start, test.stall)
			if test.want == "" && err != nil || test.want != "" && (err == nil || !strings.Contains(err.Error(), test.want)) {
				t.Fatalf("Wait returned %v, want %q", err, test.want)
			}
		})
	}
}

// TestPrintResult reports each picture with how long it took, or why there is
// none, and what it was drawn without.
func TestPrintResult(t *testing.T) {
	file := filepath.Join(t.TempDir(), "lamp.png")
	picture := Picture{File: file, Subject: "models/lamp.vmdl_c"}
	for _, test := range []struct {
		result *ShotResult
		mark   report.Mark
		label  string
		text   string
		drawn  bool
	}{
		{&ShotResult{DrawMs: 1500}, report.Good, "", file + " (1.5 s)", true},
		{&ShotResult{LoadMs: 2000, DrawMs: 100}, report.None, "loaded", "models/lamp.vmdl_c in 2.0 s", true},
		{&ShotResult{Missing: []string{"a.vmat_c"}}, report.Warn, "", "models/lamp.vmdl_c: drawn without a.vmat_c", true},
		{&ShotResult{Error: "no meshes"}, report.Fail, "", "models/lamp.vmdl_c: no meshes", false},
	} {
		var lines []*report.Line
		drawn, err := picture.save(test.result, func(r report.Report) {
			if line := r.Line(); line != nil {
				lines = append(lines, line)
			}
		})
		if err != nil {
			t.Fatalf("%v: save returned %v", test.result, err)
		}
		matched := false
		for _, line := range lines {
			if line.Mark == test.mark && line.Label == test.label && strings.Contains(line.Text, test.text) {
				matched = true
				break
			}
		}
		if drawn != test.drawn || !matched {
			t.Errorf("%v reported %v and drew %v, want mark=%v label=%q text=%q drawn=%v", test.result, lines, drawn, test.mark, test.label, test.text, test.drawn)
		}
	}
}

// TestDrawEndsWithItsBrowser gives up when the browser leaves before it drew
// every shot, and when the command is interrupted while a person has yet to
// open the page.
func TestDrawEndsWithItsBrowser(t *testing.T) {
	// Draw one shot that no page ever asks for.
	draw := func(ctx context.Context, browser string) error {
		// Serve on an ephemeral loopback port.
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		pictures := []Picture{{Shot: &Shot{}, File: filepath.Join(t.TempDir(), "a.png"), Subject: "a"}}
		return Shoot(ctx, listener, t.TempDir(), Unavailable(errors.New("no game")), pictures, browser, func(report.Report) {})
	}

	// This test's own program refuses a browser's flags, so it exits at once.
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := draw(t.Context(), exe); err == nil || !strings.Contains(err.Error(), "the browser left") {
		t.Errorf("a browser that exits early gave %v", err)
	}
	stopped, stop := context.WithCancel(t.Context())
	stop()
	if err := draw(stopped, NoBrowser); !errors.Is(err, context.Canceled) {
		t.Errorf("an interrupted render gave %v", err)
	}
}
