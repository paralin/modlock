package mount

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing/fstest"

	"github.com/paralin/modlock/panorama"
	s2panorama "github.com/paralin/modlock/source2/panorama"
	"github.com/paralin/modlock/source2/vpk"
	"github.com/pkg/errors"
)

const (
	// newsLayout is the stock layout the package shadows. The game loads it
	// at startup inside the hideout HUD and keeps it for the whole process,
	// so a script it includes can draw over the HUD in every match.
	newsLayout = "panorama/layout/latest_news.xml"
	// bootScript loads the renderer's layout from the news layout.
	bootScript = "panorama/scripts/modlock/boot.js"
	// bridgeAttribute names the attribute of the renderer's panel that holds
	// the relay page's URL, which the renderer reads before it loads the page.
	bridgeAttribute = "modlock_bridge"
)

// Renderer is the built scripts that draw the mods' interfaces in the game.
type Renderer struct {
	// Script draws each mod's tree; it installs as scripts/modlock/ui.js.
	Script []byte
	// Layout is the library a mod's layout includes to read its data and
	// routes; it installs as scripts/modlock/layout.js.
	Layout []byte
}

// rendererFiles compiles the renderer's files: the installed news layout
// with the boot script added, the boot script naming the relay page bridge,
// and the renderer's layout and scripts.
func rendererFiles(citadel string, renderer *Renderer, bridge string) (fstest.MapFS, error) {
	// Read the game's news layout from its stock package.
	stock, err := vpk.OpenArchive(filepath.Join(citadel, packageArchive))
	if err != nil {
		return nil, err
	}
	compiled, err := stock.ReadFile(strings.TrimSuffix(newsLayout, ".xml") + ".vxml_c")
	if err != nil {
		return nil, errors.Wrap(err, "read the game's news layout")
	}

	// Decompile the news layout and add the boot script to it.
	news, err := s2panorama.Decompile(compiled)
	if err != nil {
		return nil, errors.Wrap(err, "read the game's news layout")
	}
	news, err = withScript(news, "file://{resources}/scripts/modlock/boot.js")
	if err != nil {
		return nil, err
	}

	// Compile the renderer's files against the stock package.
	return s2panorama.CompileTree("modlock_dev", fstest.MapFS{
		newsLayout:                           {Data: []byte(news)},
		bootScript:                           {Data: []byte(bootSource(bridge))},
		"panorama/layout/modlock/ui.xml":     {Data: panorama.Layout},
		"panorama/scripts/modlock/ui.js":     {Data: renderer.Script},
		"panorama/scripts/modlock/layout.js": {Data: renderer.Layout},
	}, stock.ReadFile)
}

// bootSource returns the boot script, which creates a pass-through panel in
// the news layout, gives it the relay page's URL bridge unless it is empty,
// and loads the renderer into it.
func bootSource(bridge string) string {
	var attribute string
	if bridge != "" {
		quoted, _ := json.Marshal(bridge)
		attribute = "  host.SetAttributeString('" + bridgeAttribute + "', " + string(quoted) + ")\n"
	}
	return `(function () {
  var host = $.CreatePanel('Panel', $.GetContextPanel(), 'ModlockUiHost')
  host.hittest = false
` + attribute + `  host.BLoadLayout('file://{resources}/layout/modlock/ui.xml', false, false)
})()
`
}

// withScript adds an include of the script at src to a layout's scripts.
func withScript(layout, src string) (string, error) {
	include := `<include src="` + src + `" />`
	switch {
	case strings.Contains(layout, "<scripts>"):
		return strings.Replace(layout, "<scripts>", "<scripts>\n"+include, 1), nil
	case strings.Contains(layout, "<root>"):
		return strings.Replace(layout, "<root>", "<root>\n<scripts>"+include+"</scripts>", 1), nil
	default:
		return "", errors.New("the game's news layout has no root to add the renderer to")
	}
}
