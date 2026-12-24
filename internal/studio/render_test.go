package studio

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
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
