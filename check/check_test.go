package check

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

// TestMod checks a Go mod that starts, one that never finishes starting and
// one that imports a function the host does not offer.
func TestMod(t *testing.T) {
	for _, test := range []struct {
		mod  string
		fail string
	}{
		{"hello", ""},
		{"loop", "initialize took longer"},
		{"escape", "env.open"},
	} {
		t.Run(test.mod, func(t *testing.T) {
			dist := fstest.MapFS{
				"mod.json": {Data: []byte(`{"slug": "` + test.mod + `", "version": "0.1.0", "runtime": "RUNTIME_WASM", "entry": "mod.wasm"}`)},
				"mod.wasm": {Data: build(t, test.mod)},
			}
			_, err := Mod(context.Background(), dist)
			switch {
			case test.fail == "" && err != nil:
				t.Fatal(err)
			case test.fail != "" && (err == nil || !strings.Contains(err.Error(), test.fail)):
				t.Fatalf("got %v, want an error containing %q", err, test.fail)
			}
		})
	}
}

// TestScript accepts a JavaScript mod and refuses a runtime Modlock does not
// ship or an entry outside the mod.
func TestScript(t *testing.T) {
	for manifest, fail := range map[string]string{
		`{"slug": "js", "version": "1", "runtime": "RUNTIME_QUICKJS", "entry": "main.js"}`:    "",
		`{"slug": "js", "version": "1", "runtime": "RUNTIME_UNKNOWN", "entry": "main.js"}`:    "does not run",
		`{"slug": "js", "version": "1", "runtime": "RUNTIME_QUICKJS", "entry": "../main.js"}`: "not a file",
		`{"slug": "../js", "version": "1", "runtime": "RUNTIME_QUICKJS", "entry": "main.js"}`: "mod.json: the slug \"../js\" must be",
	} {
		dist := fstest.MapFS{"mod.json": {Data: []byte(manifest)}, "main.js": {Data: []byte("1")}}
		_, err := Mod(context.Background(), dist)
		if fail == "" && err != nil || fail != "" && (err == nil || !strings.Contains(err.Error(), fail)) {
			t.Errorf("%s: got %v, want %q", manifest, err, fail)
		}
	}
}

// build compiles the test mod in testdata/name to WebAssembly.
func build(t *testing.T, name string) []byte {
	// Build the mod for WebAssembly and read the module.
	t.Helper()
	output := filepath.Join(t.TempDir(), "mod.wasm")
	cmd := exec.Command("go", "build", "-buildmode=c-shared", "-o", output, "./testdata/"+name)
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build %s: %v\n%s", name, err, out)
	}
	module, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	return module
}

// TestMap accepts no map, a stock map, or an hl_ map the build ships, and
// refuses a map only its author's game has, such as one compiled into
// citadel/maps under another name, or an hl_ map the build left out.
func TestMap(t *testing.T) {
	shipped := fstest.MapFS{"maps/hl_arena_pit.vpk": {Data: []byte("vpk")}}
	for _, test := range []struct {
		name string
		dist fstest.MapFS
		fail string
	}{
		{"", nil, ""},
		{"dl_midtown", nil, ""},
		{"hl_arena_pit", shipped, ""},
		{"hl_arena_pit", nil, "has no maps/hl_arena_pit.vpk"},
		{"arena_pit_v1", nil, "hl_<name>"},
		{"dl_hideout", nil, "hl_<name>"},
	} {
		err := Map(test.dist, test.name)
		switch {
		case test.fail == "" && err != nil:
			t.Fatal(test.name, err)
		case test.fail != "" && (err == nil || !strings.Contains(err.Error(), test.fail)):
			t.Fatalf("%s: got %v, want an error containing %q", test.name, err, test.fail)
		}
	}
}

// TestContentName accepts files inside an addon's directory and a mod's map,
// and refuses every name that could land outside its package on some
// platform or replace a file of the game's: a climb, a backslash or a drive,
// an absolute path, a stock path, and a stock map.
func TestContentName(t *testing.T) {
	for name, addon := range map[string]string{
		"panorama/layout/arena-0123abcd/hud.vxml_c":     "arena-0123abcd",
		"models/arena-0123abcd/pawn.vmdl_c":             "arena-0123abcd",
		"materials/arena-0.1.0/a/b.vmat_c":              "arena-0.1.0",
		"shaders/vfx/arena-0123abcd/cloud_pc_50_ps.vcs": "arena-0123abcd",
		"maps/hl_arena.vpk":                             "",
		"maps/scene-arena/board.vpk":                    "scene-arena",
		"maps/scene-arena/pieces/board_2.vpk":           "scene-arena",
	} {
		if got, err := ContentName(name); err != nil || got != addon {
			t.Errorf("%s: got %q, %v, want %q", name, got, err, addon)
		}
	}
	for _, name := range []string{
		"maps/../pak01_dir.vpk",
		`maps/hl_x\..\..\pak01_dir.vpk`,
		`maps/..\..\pak01_dir.vpk`,
		`panorama/layout/arena-0123abcd/..\..\hud\hud.vxml_c`,
		"panorama/layout/arena-0123abcd/C:x.vxml_c",
		"/panorama/layout/arena-0123abcd/hud.vxml_c",
		"C:/Windows/x.vpk",
		"panorama/layout/hud/hud.vxml_c",
		"panorama/layout/arena-0123abcd",
		"models/heroes/abrams.vmdl_c",
		"maps/dl_midtown.vpk",
		"maps/hl_arena/x.vpk",
		"maps/hl_arena.bsp",
		"maps/dl_midtown/world.vwrld_c",
		"maps/scene-arena/board.vmap_c",
		"maps/scene-arena/board/world.vwrld_c",
		"maps/scene-arena/Board.vpk",
		"maps/scene-arena/.vpk",
		"maps/scene-arena/pieces/.vpk",
		"maps/scene-Arena/board.vpk",
		"maps/scene-/board.vpk",
		"maps/scene-arena/",
		"pak01_dir.vpk",
		"scripts/vscripts/x.lua",
		"shaders/vfx/sky_pc_50_ps.vcs",
		"shaders/arena-0123abcd/cloud_pc_50_ps.vcs",
		"panorama/layout/arena-0123abcd/a\x00.vxml_c",
	} {
		if _, err := ContentName(name); err == nil {
			t.Errorf("%q passed", name)
		}
	}
}

// TestContentMaps passes the played map's files and the mod's own scene map
// archives in the maps directory, and refuses loose scene files and another
// mod's scene maps.
func TestContentMaps(t *testing.T) {
	dist := fstest.MapFS{
		"maps/hl_arena.vpk":                  {Data: []byte("archive")},
		"maps/hl_arena.bsp":                  {Data: []byte("collision")},
		"maps/scene-arena/board.vpk":         {Data: []byte("archive")},
		"maps/scene-arena/pieces/hotels.vpk": {Data: []byte("archive")},
	}
	if err := Content(dist, "arena-0123abcd"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		"maps/scene-other/board.vpk",
		"maps/scene-arena/board.vmap_c",
	} {
		broken := fstest.MapFS{
			"maps/hl_arena.vpk":          {Data: []byte("archive")},
			"maps/scene-arena/board.vpk": {Data: []byte("archive")},
			bad:                          {Data: []byte("bad")},
		}
		if err := Content(broken, "arena-0123abcd"); err == nil {
			t.Errorf("passed %s", bad)
		}
	}
	// A mod whose slug starts with scene- cannot claim another mod's scene maps.
	if err := Content(fstest.MapFS{"maps/scene-arena/board.vpk": {Data: []byte("archive")}}, "scene-arena-0123abcd"); err == nil {
		t.Error("mod scene-arena claimed arena's scene maps")
	}
}

// TestSceneMap parses valid scene map archive paths and rejects invalid ones.
func TestSceneMap(t *testing.T) {
	for _, test := range []struct {
		name, slug, mapName string
		ok                  bool
	}{
		{"maps/scene-arena/board.vpk", "arena", "scene-arena/board", true},
		{"maps/scene-my-mod/pieces/board_2.vpk", "my-mod", "scene-my-mod/pieces/board_2", true},
		{"maps/hl_arena.vpk", "", "", false},
		{"maps/scene-arena/board.vmap_c", "", "", false},
		{"maps/scene-arena/Board.vpk", "", "", false},
		{"maps/scene-arena/.vpk", "", "", false},
	} {
		slug, mapName, ok := SceneMap(test.name)
		if ok != test.ok || slug != test.slug || mapName != test.mapName {
			t.Errorf("SceneMap(%q) = (%q, %q, %v), want (%q, %q, %v)", test.name, slug, mapName, ok, test.slug, test.mapName, test.ok)
		}
	}
}

// TestContentPathRoundTrip verifies that every content kind placed by
// ContentPath passes Content validation and that cross-mod or unprefixed
// placements are refused.
func TestContentPathRoundTrip(t *testing.T) {
	// Place every content kind and verify Content accepts the built tree.
	const slug = "my-mod"
	const addon = "my-mod-0123abcd"
	cases := []struct {
		kind, rest, want string
	}{
		{"layout", "hud.vxml_c", "panorama/layout/my-mod-0123abcd/hud.vxml_c"},
		{"images", "mark.vtex_c", "panorama/images/my-mod-0123abcd/mark.vtex_c"},
		{"models", "pawn.vmdl_c", "models/my-mod-0123abcd/pawn.vmdl_c"},
		{"materials", "pawn.vmat_c", "materials/my-mod/pawn.vmat_c"},
		{"particles", "spark.vpcf_c", "particles/my-mod-0123abcd/spark.vpcf_c"},
		{"shaders", "sky_pc_50_ps.vcs", "shaders/vfx/my-mod_sky_pc_50_ps.vcs"},
		{"shaders", "my-mod-water_pc_50_ps.vcs", "shaders/vfx/my-mod-water_pc_50_ps.vcs"},
		{"maps", "board.vpk", "maps/scene-my-mod/board.vpk"},
	}
	dist := fstest.MapFS{}
	for _, tc := range cases {
		got := ContentPath(tc.kind, slug, addon, tc.rest)
		if got != tc.want {
			t.Errorf("ContentPath(%q, %q, %q, %q) = %q, want %q", tc.kind, slug, addon, tc.rest, got, tc.want)
		}
		dist[got] = &fstest.MapFile{Data: []byte("ok")}
	}
	if err := Content(dist, addon); err != nil {
		t.Fatalf("Content rejected round-trip dist: %v", err)
	}

	// Refuse cross-mod placements, unprefixed shaders, and path traversal.
	for _, bad := range []string{
		ContentPath("models", "other-mod", "other-mod-0123abcd", "pawn.vmdl_c"),
		ContentPath("materials", "other-mod", "other-mod-0123abcd", "pawn.vmat_c"),
		ContentPath("shaders", "other-mod", "other-mod-0123abcd", "sky_pc_50_ps.vcs"),
		ContentPath("maps", "other-mod", "other-mod-0123abcd", "board.vpk"),
		"shaders/vfx/sky_pc_50_ps.vcs",
	} {
		if err := Content(fstest.MapFS{bad: {Data: []byte("bad")}}, addon); err == nil {
			t.Errorf("Content unexpectedly accepted %q for %s", bad, addon)
		}
	}
	if _, err := ContentName("materials/my-mod/../other/pawn.vmat_c"); err == nil {
		t.Error("ContentName accepted traversal path")
	}
}

// TestContentPathPassesContentName verifies that a guest accepts every path the
// build places content at, whether or not the mod's slug has a hyphen, and that
// no two mods build the same path, even when one's slug is another's asset name.
func TestContentPathPassesContentName(t *testing.T) {
	// Place each kind of content for each shape of slug.
	kinds := map[string]string{
		"layout":    "hud.vxml_c",
		"scripts":   "hud.vjs_c",
		"styles":    "hud.vcss_c",
		"images":    "mark.vtex_c",
		"models":    "pawn.vmdl_c",
		"materials": "stone/wall.vmat_c",
		"particles": "spark.vpcf_c",
		"shaders":   "sky_pc_50_ps.vcs",
		"maps":      "board.vpk",
	}
	owners := make(map[string]string)
	for _, slug := range []string{"arena", "a", "2048", "my-mod", "arena-assets", "arena-assets-assets", "assets", "arena-two"} {
		addon := AddonName(slug, []byte{1, 2, 3, 4})
		dist := fstest.MapFS{}
		for kind, rest := range kinds {
			place := ContentPath(kind, slug, addon, rest)
			if _, err := ContentName(place); err != nil {
				t.Errorf("ContentName refuses the %s of the mod %s: %v", kind, slug, err)
			}
			if other, taken := owners[place]; taken {
				t.Errorf("the mods %s and %s both build %s", other, slug, place)
			}
			owners[place] = slug
			dist[place] = &fstest.MapFile{Data: []byte("ok")}
		}
		if err := Content(dist, addon); err != nil {
			t.Errorf("Content refuses the mod %s: %v", slug, err)
		}
	}

	// A mod may not place files under a name without a hyphen, where the
	// game's own lie.
	for _, stock := range []string{"materials/arena/wall.vmat_c", "shaders/vfx/arena_sky_pc_50_ps.vcs"} {
		if err := Content(fstest.MapFS{stock: {Data: []byte("bad")}}, "arena-01020304"); err == nil {
			t.Errorf("Content accepts %s", stock)
		}
	}
}
