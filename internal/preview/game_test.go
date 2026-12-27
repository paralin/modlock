package preview

import (
	"image"
	"image/color"
	"image/png"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/paralin/modlock/source2/kv3"
	"github.com/paralin/modlock/source2/panorama"
	"github.com/paralin/modlock/source2/resource"
	"github.com/paralin/modlock/source2/texture"
)

// TestPageServesTheGamesContent checks the page answers with the pictures,
// style sheets and text of an install, that the mod's own files come first,
// and that a page with no install answers none.
func TestPageServesTheGamesContent(t *testing.T) {
	// Stand in for an install with a texture, a vector image, a hero, a style
	// sheet and a localization file.
	must := func(data []byte, err error) []byte {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	square := func(red uint8) []byte {
		img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
		for i := range 16 {
			img.SetNRGBA(i%4, i/4, color.NRGBA{R: red, A: 255})
		}
		return must(texture.WritePNG(img))
	}
	vector := "\x20\x00\x00\x00" + `<svg width="4" height="8"><path d="M0 0"/></svg>`
	heroes := must(kv3.Encode(map[string]any{"hero_test": map[string]any{
		"m_HeroID":            int64(13),
		"m_strIconImageSmall": "file://{images}/heroes/test_sm.psd",
	}}))
	archive := fstest.MapFS{
		"panorama/images/heroes/test_sm_psd.vtex_c": {Data: square(200)},
		"panorama/images/icon.vsvg_c":               {Data: must(resource.Write(0, []resource.Block{{Tag: "DATA", Data: []byte(vector)}}))},
		"panorama/styles/stock.vcss_c":              {Data: must(panorama.Compile("", "panorama/styles/stock.css", []byte(".A { width: 1px; }"), nil))},
		"scripts/heroes.vdata_c":                    {Data: must(resource.Write(0, []resource.Block{{Tag: "DATA", Data: heroes}}))},
	}
	loose := fstest.MapFS{"resource/localization/hud/hud_english.txt": {
		Data: []byte("\"lang\"\n{\n\t\"Tokens\"\n\t{\n\t\t\"hero_test:n\"\t\"Tester\"\n\t\t\"Hud_Souls:n\"\t\"Souls \\\"now\\\"\"\n\t}\n}\n"),
	}}

	// Build a mod with one image of its own.
	built := t.TempDir()
	images := filepath.Join(built, "panorama", "images", "arena-1a2b3c4d")
	if err := os.MkdirAll(images, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(images, "logo_png.vtex_c"), square(90), 0o644); err != nil {
		t.Fatal(err)
	}
	page := New(t.TempDir(), built, false, nil)
	page.game = gameOf(func(name string) ([]byte, error) { return fs.ReadFile(archive, name) }, loose)
	get := func(path string) *httptest.ResponseRecorder {
		answer := httptest.NewRecorder()
		page.ServeHTTP(answer, httptest.NewRequest(http.MethodGet, "http://localhost:4000"+path, nil))
		return answer
	}

	// A texture answers as a PNG by its source, its resource or its hero, and
	// the mod's by its slug.
	for path, red := range map[string]uint32{
		"/images/heroes/test_sm.psd":      200,
		"/images/heroes/test_sm_psd.vtex": 200,
		"/heroes/13/small":                200,
		"/images/arena/logo.png":          90,
	} {
		answer := get(path)
		img, err := png.Decode(answer.Body)
		if err != nil {
			t.Fatalf("%s: %d %v", path, answer.Code, err)
		}
		if got, _, _, _ := img.At(1, 1).RGBA(); got>>8 != red {
			t.Errorf("%s is %d red, want %d", path, got>>8, red)
		}
	}

	// A vector image, a sheet and a token answer as the page reads them.
	for path, want := range map[string]string{
		"/images/icon.svg":                         `<svg preserveAspectRatio="none" width="4"`,
		"/styles/stock.css":                        "width",
		"/text.json?token=hud_souls&token=missing": `{"hud_souls":"Souls \"now\""}`,
		"/text.json?hero=13&hero=99&hero=x":        `{"hero/13":"Tester"}`,
	} {
		if answer := get(path); answer.Code != http.StatusOK || !strings.Contains(answer.Body.String(), want) {
			t.Errorf("%s: %d %q", path, answer.Code, answer.Body.String())
		}
	}

	// The browser asks again for a game image, which the mod's own may replace.
	if got := get("/images/icon.svg").Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("a game image is sent with Cache-Control %q", got)
	}

	// A page with no install, a missing picture and a path out of the images
	// find nothing.
	for _, path := range []string{"/images/none.png", "/heroes/13/vertical", "/heroes/99/small", "/images/../scripts/heroes.vdata"} {
		if answer := get(path); answer.Code == http.StatusOK {
			t.Errorf("%s answered %q", path, answer.Body.String())
		}
	}
	page.game = newGame("")
	for _, path := range []string{"/images/icon.svg", "/heroes/13/small", "/styles/stock.css"} {
		if answer := get(path); answer.Code != http.StatusNotFound {
			t.Errorf("%s without an install: %d", path, answer.Code)
		}
	}
}
