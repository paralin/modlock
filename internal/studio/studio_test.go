package studio

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestHandlerRejectsCrossOriginAndDNSRebinding(t *testing.T) {
	dir := t.TempDir()
	h := Handler(dir, nil, nil)

	// DNS rebinding: non-loopback Host header must be refused.
	req := httptest.NewRequest(http.MethodGet, "http://evil.example:7777/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("non-loopback Host got %d, want 403", rec.Code)
	}

	// Cross-origin POST must be refused.
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:7777/api/render/shot/0", strings.NewReader("x"))
	req.Header.Set("Origin", "https://evil.example")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin POST got %d, want 403", rec.Code)
	}

	// Same-origin loopback request passes the guard.
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:7777/", nil)
	req.Header.Set("Origin", "http://127.0.0.1:7777")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code == http.StatusForbidden {
		t.Fatalf("same-origin loopback GET got 403")
	}
}

// TestCallTint checks that a draw call keeps the tint and opacity the map
// compiler gave it, and that a plain one has none.
func TestCallTint(t *testing.T) {
	plain := map[string]any{"m_vTintColor": []any{1.0, 1.0, 1.0}, "m_flAlpha": 1.0}
	if got := callTint(plain); got != nil {
		t.Errorf("a plain call's tint = %v", got)
	}
	patch := map[string]any{"m_vTintColor": []any{0.5, 0.25, 0.125}, "m_flAlpha": 0.75}
	if got := callTint(patch); !slices.Equal(got, []float32{0.5, 0.25, 0.125, 0.75}) {
		t.Errorf("an overlay's tint = %v", got)
	}
	if got := callTint(map[string]any{"m_flAlpha": 0.5}); !slices.Equal(got, []float32{1, 1, 1, 0.5}) {
		t.Errorf("a faded call's tint = %v", got)
	}
}
