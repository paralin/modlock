package panorama

import (
	"fmt"
	"io/fs"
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
		if _, exists := out[name]; exists {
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

	// Compile everything but the sheets, which wait for the images they name.
	var sheets []string
	err := fs.WalkDir(tree, ".", func(name string, entry fs.DirEntry, err error) error {
		// Read each regular file, leaving the sheets for last.
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		compiled, ok := Compiled(name)
		ok = ok && strings.HasPrefix(name, "panorama/")
		if ok && strings.HasSuffix(name, ".css") {
			sheets = append(sheets, name)
			return nil
		}
		data, err := fs.ReadFile(tree, name)
		if err != nil {
			return err
		}

		// Keep everything outside Panorama's sources as it is.
		if !ok {
			return add(name, data)
		}
		if data, err = Compile(addon, name, data, nil); err != nil {
			return err
		}
		return add(compiled, data)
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
		if data, err = Compile(addon, name, data, read); err != nil {
			return nil, err
		}
		compiled, _ := Compiled(name)
		if err := add(compiled, data); err != nil {
			return nil, err
		}
		wrapper, source, ok := SheetLayout(name)
		if !ok {
			continue
		}
		if data, err = Compile(addon, wrapper, source, nil); err != nil {
			return nil, err
		}
		compiled, _ = Compiled(wrapper)
		if err := add(compiled, data); err != nil {
			return nil, err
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
	source := fmt.Sprintf("<root>\n  <styles>\n    <include src=\"file://{resources}/styles/%s\" />\n  </styles>\n  <Panel />\n</root>\n", rest)
	return "panorama/layout/" + rest + ".xml", []byte(source), true
}
