package assets

import (
	"os"
	"strings"
	"testing"
)

// menu is an addon's content: a layout, its script and its style sheet.
var menu = map[string]string{
	"content/panorama/layout/menu.xml": "<root>\n\t<Panel class=\"menu\">\n\t\t<Label id=\"title\" text=\"Hello\" />\n\t</Panel>\n</root>\n",
	"content/panorama/scripts/menu.js": "$.Msg('hello')\n",
	"content/panorama/styles/menu.css": ".menu { width: 100%; }\n",
}

// TestPanoramaCompiles writes an addon's compiled files into an archive named
// after its directory, or into the directory asked for, and reads each back as
// its source.
func TestPanoramaCompiles(t *testing.T) {
	// Compile to the default archive and to a directory.
	useProject(t, menu)
	if text := printed(t, "panorama", "compile", "content/"); text != "compiled 3 files into content.vpk\n" {
		t.Errorf("compile printed %q", text)
	}
	if text := printed(t, "panorama", "compile", "-o", "tree", "--addon", "menu", "content"); text != "compiled 3 files into tree\n" {
		t.Errorf("compile into a directory printed %q", text)
	}

	// Read the sources back from both.
	for name, want := range map[string]string{
		"panorama/layout/menu.vxml_c": `<Label id="title" text="Hello" />`,
		"panorama/scripts/menu.vjs_c": "$.Msg('hello')",
		"panorama/styles/menu.vcss_c": "width: 100%;",
	} {
		for _, args := range [][]string{
			{"panorama", "decompile", "--archive", "content.vpk", name},
			{"panorama", "decompile", "tree/" + name},
		} {
			if text := printed(t, args...); !strings.Contains(text, want) {
				t.Errorf("modlock %v lacks %q:\n%s", args, want, text)
			}
		}
	}
}

// TestPanoramaRefusals names what is missing, and writes nothing when a source
// does not compile.
func TestPanoramaRefusals(t *testing.T) {
	useProject(t, map[string]string{"content/panorama/layout/menu.xml": "<root><Panel></root>"})
	refused(t, "name the addon's content directory", "panorama", "compile")
	refused(t, "menu.xml", "panorama", "compile", "content")
	if _, err := os.Stat("content.vpk"); !os.IsNotExist(err) {
		t.Errorf("a failed compile left content.vpk: %v", err)
	}
	refused(t, "name one file", "panorama", "decompile")
	refused(t, "", "panorama", "decompile", "content/panorama/layout/menu.xml")
}
