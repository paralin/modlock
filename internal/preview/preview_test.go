package preview

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paralin/modlock/source2/panorama"
)

// TestScriptServesTheBuiltSource checks the page answers a layout's script
// include with the script's source from the build, and nothing outside the
// build's scripts.
func TestScriptServesTheBuiltSource(t *testing.T) {
	// Build one script into a mod's content addon.
	built := t.TempDir()
	source := []byte("Modlock.data((value) => $.Msg(value))\n")
	compiled, err := panorama.Compile("arena-1a2b", "panorama/scripts/board.js", source, nil)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(built, "panorama", "scripts", "arena-1a2b")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "board.vjs_c"), compiled, 0o644); err != nil {
		t.Fatal(err)
	}
	page := New(t.TempDir(), built, false, nil)

	// get answers one loopback request from the page itself.
	get := func(path string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodGet, "http://localhost:4000"+path, nil)
		answer := httptest.NewRecorder()
		page.ServeHTTP(answer, request)
		return answer
	}

	// The include's path names the addon and the script's source path.
	answer := get("/scripts/arena-1a2b/board.js")
	if answer.Code != http.StatusOK || answer.Body.String() != string(source) {
		t.Fatalf("board.js: %d %q", answer.Code, answer.Body.String())
	}
	if kind := answer.Header().Get("Content-Type"); kind != "text/javascript; charset=utf-8" {
		t.Fatalf("board.js type %q", kind)
	}

	// A missing script, another kind of file and a path out of the addon find
	// nothing.
	for _, path := range []string{
		"/scripts/arena-1a2b/missing.js",
		"/scripts/arena-1a2b/board.css",
		"/scripts/board.js",
		"/scripts/../scripts/arena-1a2b/board.js",
	} {
		if answer := get(path); answer.Code == http.StatusOK {
			t.Fatalf("%s answered %q", path, answer.Body.String())
		}
	}
}

// TestLayoutServesEveryBuiltLayout checks the page answers any layout in the
// mod's build, named by the mod's slug or by its whole addon name as a game
// path names it, and no other mod's.
func TestLayoutServesEveryBuiltLayout(t *testing.T) {
	// Build two layouts into one mod's content addon.
	built := t.TempDir()
	dir := filepath.Join(built, "panorama", "layout", "board-game-1322e7f1")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"hud", "property"} {
		source := []byte(`<root><Panel id="` + name + `" /></root>`)
		compiled, err := panorama.Compile("board-game-1322e7f1", "panorama/layout/"+name+".xml", source, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name+".vxml_c"), compiled, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	page := New(t.TempDir(), built, false, nil)
	get := func(path string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodGet, "http://localhost:4000"+path, nil)
		answer := httptest.NewRecorder()
		page.ServeHTTP(answer, request)
		return answer
	}

	// Each layout answers by the slug and by the addon name.
	for _, path := range []string{
		"/layout/board-game/hud.xml",
		"/layout/board-game/property.xml",
		"/layout/board-game-1322e7f1/hud.xml",
		"/layout/board-game-1322e7f1/property.xml",
	} {
		answer := get(path)
		if answer.Code != http.StatusOK || !strings.Contains(answer.Body.String(), "<Panel") {
			t.Fatalf("%s: %d %q", path, answer.Code, answer.Body.String())
		}
	}

	// Another slug, though a prefix of this one, and a missing layout find
	// nothing.
	for _, path := range []string{
		"/layout/board/hud.xml",
		"/layout/board-game/missing.xml",
		"/layout/board-game-00000000/hud.xml",
	} {
		if answer := get(path); answer.Code == http.StatusOK {
			t.Fatalf("%s answered %q", path, answer.Body.String())
		}
	}
}
