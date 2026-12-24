package studio

import (
	"bytes"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/paralin/modlock/internal/studio/sound"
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

// TestSoundArchive exercises real archive metadata, payloads and HTTP seeking.
func TestSoundArchive(t *testing.T) {
	game := os.Getenv("STUDIO_TEST_GAME")
	if game == "" {
		t.Skip("set STUDIO_TEST_GAME to game/citadel")
	}
	assets := OpenAssets(game)
	if assets.Err() != nil {
		t.Fatal(assets.Err())
	}
	handler := Handler(t.TempDir(), assets, nil)
	count := 0
	for _, name := range assets.archives[0].Names() {
		if !strings.HasSuffix(name, ".vsnd_c") {
			continue
		}
		data, err := assets.archives[0].ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		desc, audio, err := sound.Read(data)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if desc.Unavailable != "" {
			continue
		}
		request := httptest.NewRequest("GET", "http://127.0.0.1:7777/api/assets/sound/"+name+"?audio=1", nil)
		request.Header.Set("Range", "bytes=0-3")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusPartialContent || !bytes.Equal(response.Body.Bytes(), audio[:4]) {
			t.Fatalf("range: %d %q", response.Code, response.Body.String())
		}
		t.Logf("%s: v%d %s %.2fs %dHz %dch", name, binary.LittleEndian.Uint16(data[6:]), desc.Format, desc.Duration, desc.SampleRate, desc.Channels)
		count++
		if count == 3 {
			return
		}
	}
	t.Fatal("archive did not contain three playable sounds")
}
