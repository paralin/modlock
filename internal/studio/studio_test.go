package studio

import (
	"net/http"
	"net/http/httptest"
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
