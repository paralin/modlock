package panorama

import (
	"io/fs"
	"path"
	"strings"
	"testing/fstest"

	"github.com/pkg/errors"
)

// CompileTree compiles the addon content directory tree, such as
// content/citadel_addons/<addon>, into the addon's game files: each layout,
// script, style sheet and image under panorama/ becomes its compiled resource,
// and every other file is kept as it is, so already compiled resources ship
// beside them. Each style sheet under panorama/styles/<dir>/ also gets its
// sheet layout (see SheetLayout). game reads a file from the game's own
// archive, such as panorama/images/x_png.vtex_c, so a sheet that names a stock
// image records its size as the game's sheets do; nil reads none.
func CompileTree(addon string, tree fs.FS, game func(name string) ([]byte, error)) (fstest.MapFS, error) {
	// Collect the output, refusing a name written twice.
	out := fstest.MapFS{}
	add := func(name string, data []byte) error {
		if out[name] != nil {
			return errors.Errorf("%s is both compiled from source and present as a file", name)
		}
		out[name] = &fstest.MapFile{Data: data, Mode: 0o644}
		return nil
	}

	// A sheet's images are the addon's own compiled images, then the game's.
	read := func(name string) ([]byte, error) {
		data, err := fs.ReadFile(out, name)
		if err == nil || game == nil {
			return data, err
		}
		return game(name)
	}
	compile := func(name string, source []byte) error {
		data, err := Compile(addon, name, source, read)
		if err != nil {
			return err
		}
		compiled, _ := Compiled(name)
		return add(compiled, data)
	}

	// Compile everything but the sheets, which wait for the images they name,
	// and keep everything outside Panorama's sources as it is.
	var sheets []string
	err := fs.WalkDir(tree, ".", func(name string, entry fs.DirEntry, err error) error {
		// Leave the sheets for last.
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		_, isSource := Compiled(name)
		isSource = isSource && strings.HasPrefix(name, "panorama/")
		if isSource && path.Ext(name) == ".css" {
			sheets = append(sheets, name)
			return nil
		}

		// Compile a source, or keep any other file.
		data, err := fs.ReadFile(tree, name)
		if err != nil {
			return err
		}
		if !isSource {
			return add(name, data)
		}
		return compile(name, data)
	})
	if err != nil {
		return nil, err
	}

	// Compile each sheet, and the layout beside it.
	for _, name := range sheets {
		data, err := fs.ReadFile(tree, name)
		if err != nil {
			return nil, err
		}
		if err := compile(name, data); err != nil {
			return nil, err
		}
		if wrapper, source, ok := SheetLayout(name); ok {
			if err := compile(wrapper, source); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// SheetLayout returns the layout the build writes beside the style sheet at
// name, such as panorama/layout/<dir>/hud.css.xml for
// panorama/styles/<dir>/hud.css, with its source, and whether name is such a
// sheet. The layout includes the sheet and draws nothing, so loading it into a
// panel styles the panels a script adds beneath it; Modlock's interface
// renderer loads a mod's sheets this way.
func SheetLayout(name string) (string, []byte, bool) {
	rest, ok := strings.CutPrefix(name, "panorama/styles/")
	if !ok || !strings.HasSuffix(rest, ".css") || !strings.Contains(rest, "/") {
		return "", nil, false
	}
	source := "<root>\n  <styles>\n    <include src=\"file://{resources}/styles/" + rest + "\" />\n  </styles>\n  <Panel />\n</root>\n"
	return "panorama/layout/" + rest + ".xml", []byte(source), true
}
