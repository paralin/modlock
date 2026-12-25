package assets

import (
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paralin/modlock/source2/texture"
)

// TestVPKKeepsFiles packs a directory, lists it and unpacks the same files,
// all of them or those under the paths named.
func TestVPKKeepsFiles(t *testing.T) {
	// Pack and list the directory.
	useProject(t, map[string]string{"game/scripts/a.txt": "one", "game/scripts/b.txt": "three", "game/maps/c.txt": "x"})
	if text := printed(t, "vpk", "pack", "game", "out/a.vpk"); text != "packed out/a.vpk\n" {
		t.Errorf("pack printed %q", text)
	}
	list := printed(t, "vpk", "list", "out/a.vpk")
	for _, want := range []string{"         3  scripts/a.txt\n", "         5  scripts/b.txt\n", "         1  maps/c.txt\n"} {
		if !strings.Contains(list, want) {
			t.Errorf("list lacks %q:\n%s", want, list)
		}
	}

	// Unpack every file, then only some.
	if text := printed(t, "vpk", "unpack", "out/a.vpk", "all"); text != "unpacked 3 files into all\n" {
		t.Errorf("unpack printed %q", text)
	}
	if got := contents(t, "all/scripts/b.txt"); got != "three" {
		t.Errorf("unpacked %q", got)
	}
	if text := printed(t, "vpk", "unpack", "out/a.vpk", "some", "Scripts/", "maps/c"); text != "unpacked 2 files into some\n" {
		t.Errorf("unpack of a path printed %q", text)
	}
	if _, err := os.Stat("some/maps"); !os.IsNotExist(err) {
		t.Errorf("a path that only begins a name was unpacked: %v", err)
	}
}

// TestVPKDecompiles writes Panorama resources as their sources and a PNG
// beside each texture, and keeps a texture it cannot decode.
func TestVPKDecompiles(t *testing.T) {
	// Pack a compiled addon with a texture and a file that only claims to be
	// one.
	useProject(t, menu)
	printed(t, "panorama", "compile", "-o", "game", "content")
	icon, err := texture.WritePNG(image.NewNRGBA(image.Rect(0, 0, 4, 2)))
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"icon_png.vtex_c": icon, "bad.vtex_c": []byte("bad")} {
		if err := writeFile(filepath.Join("game", "panorama", "images", name), data); err != nil {
			t.Fatal(err)
		}
	}
	printed(t, "vpk", "pack", "game", "a.vpk")

	// Unpack the sources.
	text := printed(t, "vpk", "unpack", "--decompile", "a.vpk", "src")
	if !strings.Contains(text, "kept panorama/images/bad.vtex_c compiled:") || !strings.HasSuffix(text, "unpacked 5 files into src\n") {
		t.Errorf("unpack printed %q", text)
	}
	if got := contents(t, "src/panorama/scripts/menu.js"); !strings.Contains(got, "$.Msg('hello')") {
		t.Errorf("the script came back as %q", got)
	}
	for name, exists := range map[string]bool{
		"panorama/scripts/menu.vjs_c":     false,
		"panorama/images/icon_png.png":    true,
		"panorama/images/icon_png.vtex_c": true,
		"panorama/images/bad.png":         false,
		"panorama/images/bad.vtex_c":      true,
	} {
		if _, err := os.Stat(filepath.Join("src", filepath.FromSlash(name))); (err == nil) != exists {
			t.Errorf("%s: %v, want it to exist: %v", name, err, exists)
		}
	}
}

// TestVPKRefusals names what a command lacks and what an archive does not
// hold.
func TestVPKRefusals(t *testing.T) {
	useProject(t, map[string]string{"game/panorama/layout/a.vxml_c": "bad"})
	printed(t, "vpk", "pack", "game", "a.vpk")
	refused(t, "name the directory and the archive", "vpk", "pack", "game")
	refused(t, "name the archive", "vpk", "list")
	refused(t, "missing.vpk", "vpk", "list", "missing.vpk")
	refused(t, "name the archive and a directory", "vpk", "unpack", "a.vpk")
	refused(t, "missing.vpk", "vpk", "unpack", "missing.vpk", "out")
	refused(t, "a.vpk holds nothing under maps, scripts", "vpk", "unpack", "a.vpk", "out", "maps", "scripts")
	refused(t, "panorama/layout/a.vxml_c", "vpk", "unpack", "--decompile", "a.vpk", "out")
}
