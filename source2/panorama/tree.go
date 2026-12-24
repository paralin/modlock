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
	// Compile everything but the sheets, which wait for the images they name.
	b := &treeBuild{addon: addon, tree: tree, game: game, out: fstest.MapFS{}}
	if err := fs.WalkDir(tree, ".", b.visit); err != nil {
		return nil, err
	}
	for _, name := range b.sheets {
		if err := b.sheet(name); err != nil {
			return nil, err
		}
	}
	return b.out, nil
}

// treeBuild is one CompileTree.
type treeBuild struct {
	// addon names the addon.
	addon string
	// tree is the addon's content.
	tree fs.FS
	// game reads a file from the game's archive, or is nil.
	game func(name string) ([]byte, error)
	// out holds the output so far.
	out fstest.MapFS
	// sheets are the style sheets still to compile.
	sheets []string
}

// visit compiles or copies one file of the tree, leaving the sheets for last.
func (b *treeBuild) visit(name string, entry fs.DirEntry, err error) error {
	// Read each regular file but the sheets.
	if err != nil || !entry.Type().IsRegular() {
		return err
	}
	_, ok := Compiled(name)
	ok = ok && strings.HasPrefix(name, "panorama/")
	if ok && strings.HasSuffix(name, ".css") {
		b.sheets = append(b.sheets, name)
		return nil
	}
	data, err := fs.ReadFile(b.tree, name)
	if err != nil {
		return err
	}

	// Keep everything outside Panorama's sources as it is.
	if !ok {
		return b.add(name, data)
	}
	return b.compile(name, data, nil)
}

// sheet compiles a style sheet, and the layout beside it.
func (b *treeBuild) sheet(name string) error {
	// Compile the sheet, which reads the ones it imports.
	data, err := fs.ReadFile(b.tree, name)
	if err != nil {
		return err
	}
	if err := b.compile(name, data, b.read); err != nil {
		return err
	}

	// Write the layout that loads it, which a sheet outside a directory of
	// panorama/styles does not get.
	wrapper, source, ok := SheetLayout(name)
	if !ok {
		return nil
	}
	return b.compile(wrapper, source, nil)
}

// compile adds the resource the source at name compiles to.
func (b *treeBuild) compile(name string, source []byte, read func(name string) ([]byte, error)) error {
	data, err := Compile(b.addon, name, source, read)
	if err != nil {
		return err
	}
	compiled, _ := Compiled(name)
	return b.add(compiled, data)
}

// add adds a file to the output, refusing a name written twice.
func (b *treeBuild) add(name string, data []byte) error {
	if _, exists := b.out[name]; exists {
		return errors.Errorf("%s is both compiled from source and present as a file", name)
	}
	b.out[name] = &fstest.MapFile{Data: data, Mode: 0o644}
	return nil
}

// read reads an image a sheet names: the addon's own compiled one, then the
// game's.
func (b *treeBuild) read(name string) ([]byte, error) {
	data, err := fs.ReadFile(b.out, name)
	if err == nil || b.game == nil {
		return data, err
	}
	return b.game(name)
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
