package project

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paralin/modlock/check"
	"github.com/paralin/modlock/source2/panorama"
	"github.com/paralin/modlock/source2/vpk/vpktest"
	"github.com/paralin/modlock/src/wasm"
)

// played is the map archive newContent's earlier build shipped, which a content
// build must leave alone.
const played = "played map"

// writeFile writes content to the file name, a slash path, in dir.
func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	file := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// newContent lays out the project of the mod parry with a layout that loads
// its script, a style sheet, a compiled model, two scene maps, an editor's
// hidden file, and an earlier build's played map.
func newContent(t *testing.T) *Project {
	t.Helper()
	dir := t.TempDir()
	for name, content := range map[string]string{
		"content/layout/panel.xml":      `<root><scripts><include src="file://{resources}/scripts/{addon}/panel.js" /></scripts><Panel /></root>`,
		"content/scripts/panel.js":      "$.Msg('{addon} stays as written outside a path');",
		"content/styles/panel.css":      ".Mark { background-image: url('file://{images}/{addon}/mark.png'); }",
		"content/layout/.panel.xml.swp": "swap",
		"content/layout/.cache/old.xml": "<root />",
		"content/models/pawn.vmdl_c":    "compiled",
		"content/particles/glow.vpcf_c": "effect",
		"content/maps/board.vpk":        string(vpktest.Archive("maps/scene-parry/board.vmap_c", "maps/scene-parry/board/world.vwrld_c")),
		"content/maps/pieces/hotel.vpk": string(vpktest.Archive("maps/scene-parry/pieces/hotel.vmap_c")),
		BuildDir + "/maps/hl_arena.vpk": played,
	} {
		writeFile(t, dir, name, content)
	}
	return &Project{Dir: dir, Manifest: &wasm.Manifest{Slug: "parry", Version: "1.2.0", Language: wasm.Manifest_LANGUAGE_TYPESCRIPT}}
}

// buildAddon builds p's content and returns its addon's name.
func buildAddon(t *testing.T, p *Project) string {
	t.Helper()
	if err := p.buildContent(); err != nil {
		t.Fatal(err)
	}
	return check.Addon(p.Manifest)
}

// TestContentAddon names the addon by its content, so a new version with the
// same content keeps it, and passes the publishing check under that name only.
func TestContentAddon(t *testing.T) {
	// Build two versions of the same content.
	p := newContent(t)
	addon := buildAddon(t, p)
	if err := check.ContentAddon(p.Manifest); err != nil || !strings.HasPrefix(addon, "parry-") || addon == "parry-1.2.0" {
		t.Fatalf("addon %q, %v; want the slug and a digest of the content", addon, err)
	}
	p.Manifest.Version = "1.2.1"
	if again := buildAddon(t, p); again != addon {
		t.Errorf("a new version with the same content renamed the addon %q to %q", addon, again)
	}

	// The built content belongs to that addon.
	if err := check.Content(os.DirFS(p.Output()), addon); err != nil {
		t.Error(err)
	}
	if err := check.Content(os.DirFS(p.Output()), "parry-1.1.0"); err == nil {
		t.Error("content under another release's name passed")
	}
}

// TestContentFiles compiles each kind of content into its addon's directories,
// with the addon named in its paths, and leaves hidden files out.
func TestContentFiles(t *testing.T) {
	// The layout loads its script, and the sheet its image, from the addon.
	p := newContent(t)
	addon := buildAddon(t, p)
	built := filepath.Join(p.Output(), check.ContentDir)
	layout, err := os.ReadFile(filepath.Join(built, "layout", addon, "panel.vxml_c"))
	if err != nil {
		t.Fatal(err)
	}
	if source, err := panorama.Decompile(layout); err != nil || !strings.Contains(source, "panorama/scripts/"+addon+"/panel.vjs") {
		t.Errorf("layout %q, %v; want the script under the addon's name", source, err)
	}
	sheet, err := os.ReadFile(filepath.Join(built, "styles", addon, "panel.vcss_c"))
	if err != nil {
		t.Fatal(err)
	}
	if source, err := panorama.DecompileStyle(sheet); err != nil || !strings.Contains(source, "s2r://panorama/images/"+addon+"/mark_png.vtex") {
		t.Errorf("sheet %q, %v; want the image under the addon's name", source, err)
	}
	if _, err := os.Stat(filepath.Join(built, "scripts", addon, "panel.vjs_c")); err != nil {
		t.Error(err)
	}

	// Models and particles ship as written, under the addon's name and the
	// mod's asset name. A scene panel's map archives go under the
	// slug's scene maps, beside the played map, which stays.
	for name, want := range map[string]string{
		"models/" + addon + "/pawn.vmdl_c":    "compiled",
		"models/parry-assets/pawn.vmdl_c":     "compiled",
		"particles/" + addon + "/glow.vpcf_c": "effect",
		"particles/parry-assets/glow.vpcf_c":  "effect",
		"maps/scene-parry/board.vpk":          string(vpktest.Archive("maps/scene-parry/board.vmap_c", "maps/scene-parry/board/world.vwrld_c")),
		"maps/scene-parry/pieces/hotel.vpk":   string(vpktest.Archive("maps/scene-parry/pieces/hotel.vmap_c")),
		"maps/hl_arena.vpk":                   played,
	} {
		if got, err := os.ReadFile(filepath.Join(p.Output(), filepath.FromSlash(name))); err != nil || string(got) != want {
			t.Errorf("%s %d bytes, %v; want %d bytes", name, len(got), err, len(want))
		}
	}

	// No hidden file reaches the build.
	err = filepath.WalkDir(p.Output(), func(name string, entry fs.DirEntry, err error) error {
		if strings.Contains(entry.Name(), ".swp") || strings.Contains(entry.Name(), "old") {
			t.Errorf("shipped the hidden %s", name)
		}
		return err
	})
	if err != nil {
		t.Error(err)
	}
}

// TestContentScripted tells content that runs code in players' games, a script
// or a layout that handles an event, from content that only draws.
func TestContentScripted(t *testing.T) {
	// Check what the build finds, naming its addon.
	p := newContent(t)
	scripted := func(want string) {
		t.Helper()
		want = strings.ReplaceAll(want, "{addon}", buildAddon(t, p))
		if got, err := check.Scripted(os.DirFS(p.Output())); err != nil || got != want {
			t.Errorf("scripted %q, %v; want %q", got, err, want)
		}
	}
	scripted("panorama/layout/{addon}/panel.vxml_c")

	// An event handler alone runs code, and a label does not.
	if err := os.Remove(filepath.Join(p.Dir, ContentDir, "scripts", "panel.js")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, p.Dir, "content/layout/panel.xml", `<root><Panel><Button onactivate="$.Msg('hi')" /></Panel></root>`)
	scripted("panorama/layout/{addon}/panel.vxml_c")
	writeFile(t, p.Dir, "content/layout/panel.xml", `<root><styles><include src="s2r://panorama/styles/hud.vcss_c" /></styles><Panel><Label text="Ready" /></Panel></root>`)
	scripted("")
}

// TestFingerprint leaves a note in the project, the server's log and staging
// files out of the built mod's fingerprint, so a watch does not reload the
// game for them, and moves it for a content change or a renamed file.
func TestFingerprint(t *testing.T) {
	// Build and hash the mod.
	p := newContent(t)
	fingerprint := func() [32]byte {
		t.Helper()
		buildAddon(t, p)
		sum, err := p.Fingerprint()
		if err != nil {
			t.Fatal(err)
		}
		return sum
	}
	before := fingerprint()

	// None of these changes the mod.
	for _, name := range []string{"guides/evidence.tsv", BuildDir + "/server.log", BuildDir + "/.build.lock", BuildDir + "/.content.tmp2/file"} {
		writeFile(t, p.Dir, name, "line")
		if fingerprint() != before {
			t.Errorf("%s changed the fingerprint", name)
		}
	}

	// Each of these does.
	writeFile(t, p.Dir, "content/layout/panel.xml", `<root><Panel><Label text="Go" /></Panel></root>`)
	changed := fingerprint()
	if changed == before {
		t.Error("a content change kept the fingerprint")
	}
	if err := os.Rename(filepath.Join(p.Output(), "maps", "hl_arena.vpk"), filepath.Join(p.Output(), "maps", "hl_arenb.vpk")); err != nil {
		t.Fatal(err)
	}
	if fingerprint() == changed {
		t.Error("a renamed file kept the fingerprint")
	}

	// A project that never built has nothing to hash.
	if _, err := (&Project{Dir: t.TempDir()}).Fingerprint(); err == nil {
		t.Error("a missing build has a fingerprint")
	}
}

// TestContentRefuses fails the build on a file outside a kind's directory and
// on a source the game cannot load, naming it, and keeps the last content.
func TestContentRefuses(t *testing.T) {
	p := newContent(t)
	addon := buildAddon(t, p)
	for name, data := range map[string][]byte{
		"content/notes.txt":           []byte("notes"),
		"content/models/pawn.vmdl":    []byte("source"),
		"content/maps/arena.vmap":     []byte("source"),
		"content/maps/loose.vmap_c":   []byte("loose"),
		"content/maps/BadCase.vpk":    vpktest.Archive("maps/scene-parry/BadCase.vmap_c"),
		"content/maps/wrong_path.vpk": vpktest.Archive("maps/wrong_path.vmap_c"),
		"content/maps/broken.vpk":     []byte("not an archive"),
		"content/shaders/cloud.vfx":   []byte("source"),
		"content/images/mark.tga":     []byte("source"),
	} {
		// Name the file.
		writeFile(t, p.Dir, name, string(data))
		if err := p.buildContent(); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("got %v, want an error naming %s", err, name)
		}

		// Keep the content of the build before.
		if err := check.Content(os.DirFS(p.Output()), addon); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if err := os.Remove(filepath.Join(p.Dir, filepath.FromSlash(name))); err != nil {
			t.Fatal(err)
		}
	}
}

// TestContentRemoved removes the shipped content once the project has none.
func TestContentRemoved(t *testing.T) {
	// Drop the sources of a built mod.
	p := newContent(t)
	buildAddon(t, p)
	if err := os.RemoveAll(filepath.Join(p.Dir, ContentDir)); err != nil {
		t.Fatal(err)
	}
	buildAddon(t, p)
	if p.Manifest.GetContentAddon() != "" {
		t.Errorf("the manifest names the addon %q", p.Manifest.GetContentAddon())
	}

	// Only the played map stays.
	for _, dir := range check.AddonDirs() {
		if dir == check.MapsDir {
			dir = filepath.Join(dir, check.SceneMaps("parry"))
		}
		if _, err := os.Stat(filepath.Join(p.Output(), dir)); !os.IsNotExist(err) {
			t.Errorf("%s remains: %v", dir, err)
		}
	}
	if got, err := os.ReadFile(filepath.Join(p.Output(), "maps", "hl_arena.vpk")); err != nil || string(got) != played {
		t.Errorf("the played map is %q, %v", got, err)
	}
}
