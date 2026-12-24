package devtools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paralin/modlock/mcp"
	"github.com/paralin/modlock/source2/kv3"
	"github.com/paralin/modlock/source2/panorama"
	"github.com/paralin/modlock/source2/resource"
	"github.com/paralin/modlock/source2/vpk/vpktest"
	"github.com/pkg/errors"
)

// heroes is the data of the test game's hero file.
var heroes = map[string]any{
	"hero_a": map[string]any{"m_strIconHeroCard": "a.psd", "m_vecTags": []any{"fast", "loud"}},
	"hero_b": map[string]any{"m_strIconHeroCard": strings.Repeat("b", 200)},
}

// newGame writes an installed game's archive and returns its directory.
func newGame(t *testing.T) string {
	t.Helper()
	data, err := kv3.Encode(heroes)
	if err != nil {
		t.Fatal(err)
	}
	inputs, err := kv3.Encode(map[string]any{"m_InputDependencies": []any{}})
	if err != nil {
		t.Fatal(err)
	}
	compiled, err := resource.Write(0, []resource.Block{{Tag: "RED2", Data: inputs}, {Tag: "DATA", Data: data}})
	if err != nil {
		t.Fatal(err)
	}
	layout, err := panorama.Compile("test", "panorama/layout/hud.xml", []byte(`<root><Panel class="Shop"><Label text="Buy"/></Panel></root>`), nil)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	packed := vpktest.Files(map[string][]byte{
		"scripts/heroes.vdata_c":          compiled,
		"panorama/layout/hud.vxml_c":      layout,
		"panorama/layout/shop/buy.vxml_c": layout,
		"models/a.vmdl_c":                 []byte("abc"),
	})
	if err := os.WriteFile(filepath.Join(dir, "pak01_dir.vpk"), packed, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestAssetTools reads a game's archive, and draws pictures, with nothing
// running.
func TestAssetTools(t *testing.T) {
	// Draw by writing the job's name into a file for each model.
	game := newGame(t)
	var drawn Render
	server := mcp.NewServer("modlock", "test", Instructions)
	tools := New(Config{
		Game: func() (string, error) { return game, nil },
		Render: func(_ context.Context, job Render, most int) ([]Picture, error) {
			drawn = job
			if most != 0 && len(job.Models) > most {
				return nil, errors.New("too many")
			}
			var pictures []Picture
			for _, model := range job.Models {
				picture := Picture{File: filepath.Join(job.Out, model+".png"), Subject: model}
				if model == "broken" {
					picture.Error = "no mesh"
				} else if err := os.WriteFile(picture.File, []byte("picture of "+model), 0o644); err != nil {
					return nil, err
				}
				pictures = append(pictures, picture)
			}
			return pictures, nil
		},
	})
	t.Cleanup(tools.Close)
	tools.Register(server)
	call := overStdio(t, server)
	quote := func(text string) string {
		data, err := json.Marshal(text)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	loose := filepath.Join(t.TempDir(), "loose.vdata_c")
	bare, err := kv3.Encode(map[string]any{"answer": int64(42)})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(loose, bare, 0o644); err != nil {
		t.Fatal(err)
	}

	// Each call must succeed or fail as failing says, hold every want and
	// hold no unwanted.
	for _, c := range []struct {
		name, arguments string
		failing         bool
		want            []string
		unwanted        string
	}{
		{"vpk_list", `{}`, false, []string{"pak01_dir.vpk", "2 files  panorama/", "1 files  scripts/"}, "hud"},
		{"vpk_list", `{"path":"/Panorama/Layout/"}`, false, []string{"panorama/layout/hud.vxml_c", "1 files  panorama/layout/shop/"}, "buy"},
		{"vpk_list", `{"path":"panorama/layout/hud.vxml_c"}`, false, []string{"panorama/layout/hud.vxml_c"}, "shop"},
		{"vpk_list", `{"contains":".VXML"}`, false, []string{"hud.vxml_c", "buy.vxml_c"}, "models"},
		{"vpk_list", `{"contains":"_c","limit":1}`, false, []string{"(3 more"}, ""},
		{"vpk_list", `{"path":"pano"}`, true, []string{"holds no such files"}, ""},
		{"vpk_list", `{"archive":"missing.vpk"}`, true, []string{"missing.vpk"}, ""},
		{"kv3_read", `{"file":"scripts/heroes.vdata_c","archive":"game"}`, false, []string{`"m_strIconHeroCard":"a.psd"`}, "m_InputDependencies"},
		{"kv3_read", `{"file":"scripts/heroes.vdata_c","archive":"game","block":"RED2"}`, false, []string{"m_InputDependencies"}, ""},
		{"kv3_read", `{"file":"scripts/heroes.vdata_c","archive":"game","block":"NOPE"}`, true, []string{"RED2, DATA", "no NOPE block"}, ""},
		{"kv3_read", `{"file":"scripts/heroes.vdata_c","archive":"game","path":["hero_a","m_vecTags","1"]}`, false, []string{`"loud"`}, "fast"},
		{"kv3_read", `{"file":"scripts/heroes.vdata_c","archive":"game","path":["hero_a","m_vecTags","2"]}`, true, []string{"hero_a > m_vecTags > 2", "2 items"}, ""},
		{"kv3_read", `{"file":"scripts/heroes.vdata_c","archive":"game","path":["hero_c"]}`, true, []string{"hero_c: there is no such member"}, ""},
		{"kv3_read", `{"file":"scripts/heroes.vdata_c","archive":"game","max_bytes":100}`, false, []string{"hero_a: map of 2", "hero_b: map of 1"}, "psd"},
		{"kv3_read", `{"file":"scripts/heroes.vdata_c","archive":"game","path":["hero_b"],"max_bytes":100}`, false, []string{"bbb..."}, strings.Repeat("b", 100)},
		{"kv3_read", `{"file":` + quote(loose) + `}`, false, []string{`{"answer":42}`}, ""},
		{"panorama_decompile", `{"file":"panorama/layout/hud.vxml_c","archive":"game"}`, false, []string{`class="Shop"`, `text="Buy"`}, ""},
		{"panorama_decompile", `{"file":"models/a.vmdl_c","archive":"game"}`, true, nil, ""},
		{"studio_render", `{"models":["1","2","3","4","5","6","7","8","9"]}`, true, []string{"too many"}, ""},
		{"studio_render", `{"size":4}`, true, []string{"size must be at least 16"}, ""},
	} {
		got := call(c.name, c.arguments)
		text := got.text()
		if got.Error != nil || got.Result.IsError != c.failing {
			t.Errorf("%s %s: failed %v: %s", c.name, c.arguments, got.Result.IsError, text)
		}
		for _, want := range c.want {
			if !strings.Contains(text, want) {
				t.Errorf("%s %s: got %s, want it to hold %s", c.name, c.arguments, text, want)
			}
		}
		if c.unwanted != "" && strings.Contains(text, c.unwanted) {
			t.Errorf("%s %s: got %s, which holds %s", c.name, c.arguments, text, c.unwanted)
		}
	}

	// Without a directory the pictures come back, and none stays on disk. One
	// that failed says why.
	got := call("studio_render", `{"models":["a","broken"],"views":["front:0:0"],"size":64}`)
	if content := got.Result.Content; !got.Result.IsError || len(content) != 2 || content[1].MimeType != "image/png" || string(content[1].Data) != "picture of a" || !strings.Contains(content[0].Text, `"error":"no mesh"`) {
		t.Errorf("the pictures came as %+v", got)
	}
	if strings.Contains(got.text(), drawn.Out) {
		t.Errorf("the result names a directory that is gone: %s", got.text())
	}
	if _, err := os.Stat(drawn.Out); !os.IsNotExist(err) {
		t.Errorf("the pictures' directory is left: %v", err)
	}
	if drawn.Size != 64 || len(drawn.Views) != 1 {
		t.Errorf("drew %+v", drawn)
	}

	// With one, they are saved there.
	out := t.TempDir()
	if got := call("studio_render", `{"models":["a"],"out":`+quote(out)+`}`); got.Result.IsError || len(got.Result.Content) != 1 {
		t.Errorf("saving answered %+v", got)
	}
	if data, err := os.ReadFile(filepath.Join(out, "a.png")); err != nil || string(data) != "picture of a" {
		t.Errorf("saved %q, %v", data, err)
	}
}
