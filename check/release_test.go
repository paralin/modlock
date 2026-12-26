package check

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/paralin/modlock/src/wasm"
)

// TestModRefuses refuses a built mod for each part of it that may not reach
// players, before its code runs, with the reason.
func TestModRefuses(t *testing.T) {
	for want, test := range map[string]struct{ fields, file string }{
		"names no version":                {`"version": ""`, ""},
		"is not a Deadlock map":           {`"version": "1", "map": "arena"`, ""},
		"has no maps/hl_arena.vpk":        {`"version": "1", "map": "hl_arena"`, ""},
		"eight hex digits":                {`"version": "1", "contentAddon": "other-0123abcd"`, ""},
		"outside the addon's directories": {`"version": "1"`, "models/heroes/abrams.vmdl_c"},
		`setting "2d"`:                    {`"version": "1", "settings": [{"key": "2d"}]`, ""},
		`board "2d"`:                      {`"version": "1", "boards": [{"name": "2d"}]`, ""},
		"must end in .json":               {`"version": "1"`, "locales/en.txt"},
	} {
		dist := fstest.MapFS{
			"mod.json": {Data: []byte(`{"slug": "arena", "runtime": "RUNTIME_QUICKJS", "entry": "main.js", ` + test.fields + `}`)},
			"main.js":  {Data: []byte("1")},
		}
		if test.file != "" {
			dist[test.file] = &fstest.MapFile{Data: []byte("x")}
		}
		if manifest, err := Mod(t.Context(), dist); manifest != nil || err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, %v", want, manifest, err)
		}
	}
}

// TestModuleRefuses refuses bytes that are no module.
func TestModuleRefuses(t *testing.T) {
	if err := Module(t.Context(), []byte("not a module")); err == nil {
		t.Error("bytes that are no module passed")
	}
}

// TestVersion accepts a version that can name a directory on every platform,
// and nothing else.
func TestVersion(t *testing.T) {
	for version, ok := range map[string]bool{
		"1": true, "1.2.3-play.4+build.5": true, strings.Repeat("9", 64): true,
		"": false, "../1": false, "1/2": false, `1\2`: false, "-1": false, ".1": false, "1 2": false, strings.Repeat("9", 65): false,
	} {
		if err := Version(version); (err == nil) != ok {
			t.Errorf("Version(%q) = %v, want ok %v", version, err, ok)
		}
	}
}

// TestAddon names a mod's content addon and reads the slug back from the name
// a build gives it.
func TestAddon(t *testing.T) {
	// The build names it by a digest, and an older build by the version.
	name := AddonName("my-mod", []byte{0x01, 0x23, 0xab, 0xcd, 0xef})
	if name != "my-mod-0123abcd" {
		t.Fatalf("the addon is %q, want my-mod-0123abcd", name)
	}
	manifest := &wasm.Manifest{Slug: "my-mod", Version: "1.0.0"}
	if got := Addon(manifest); got != "my-mod-1.0.0" {
		t.Errorf("without a digest the addon is %q", got)
	}
	manifest.ContentAddon = name
	if got := Addon(manifest); got != name {
		t.Errorf("the addon is %q, want %q", got, name)
	}

	// Only a digest ends a slug.
	for addon, want := range map[string]string{
		name: "my-mod", "a-0123abcd": "a", "-0123abcd": "", "my-mod-1.0.0": "", "my-mod-0123ABCD": "", "0123abcd": "", "": "",
	} {
		if slug, ok := AddonSlug(addon); slug != want || ok != (want != "") {
			t.Errorf("AddonSlug(%q) = %q, %v; want %q", addon, slug, ok, want)
		}
	}

	// A manifest names no other mod's addon.
	for addon, ok := range map[string]bool{
		"": true, name: true, "my-mod-1.0.0": false, "my-0123abcd": false, "my-mod-0123abcd9": false,
	} {
		manifest.ContentAddon = addon
		if err := ContentAddon(manifest); (err == nil) != ok {
			t.Errorf("ContentAddon(%q) = %v, want ok %v", addon, err, ok)
		}
	}
}

// TestScripted counts a script, and a layout it cannot read, as running code,
// and passes data and a mod without content.
func TestScripted(t *testing.T) {
	for file, want := range map[string]bool{
		"panorama/scripts/arena-0123abcd/hud.vjs_c":  true,
		"panorama/scripts/arena-0123abcd/hud.js":     true,
		"panorama/layout/arena-0123abcd/hud.vxml_c":  true,
		"panorama/styles/arena-0123abcd/hud.vcss_c":  false,
		"panorama/images/arena-0123abcd/mark.vtex_c": false,
		"models/arena-0123abcd/pawn.vmdl_c":          false,
	} {
		found, err := Scripted(fstest.MapFS{file: {Data: []byte("not a resource")}})
		if err != nil || (found == file) != want || !want && found != "" {
			t.Errorf("%s: found %q, %v; want it counted: %v", file, found, err, want)
		}
	}
}
