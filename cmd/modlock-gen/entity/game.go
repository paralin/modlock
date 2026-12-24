// Package entity generates the typed entity classes and the console of the
// TypeScript, Go, Luau and Python mod libraries from a game dump, the directory
// modlock-host --dump writes.
//
// Every server class that derives from CEntityInstance becomes a class with an
// accessor per field the host can read: scalars, vectors, angles, entity
// handles, strings and lists. Each field but a string can also be written. An
// accessor finds its field by name, so a game update that moves a field needs no
// new build of a mod; one that renames or drops a field needs regenerated
// classes.
//
// Each class also has a method per input it accepts that takes one value of a
// type FireInput sends, or none, and each designer name has a constructor over
// CreateEntity whose options type its spawn key values. Each console variable of
// a scalar or string type has a typed setter, and each console command a runner,
// both over ServerCommand.
//
// The output depends only on the dump, so regenerating after a game update
// changes only what the update changed.
package entity

import (
	"embed"
	"path"
	"regexp"
	"text/template"

	"github.com/paralin/modlock/cmd/modlock-gen/lang"
	"github.com/pkg/errors"
)

// templates holds a template for each file the writers write, laid out as the
// file is.
//
//go:embed templates
var templates embed.FS

// identifier matches a name every library can spell as a property or method,
// which leaves out patterns such as position%d.
var identifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Game is what a game dump gives the libraries.
type Game struct {
	// Classes are the entity root and every server entity class, each after its
	// base.
	Classes []*Class
	// Designers are the designer names a mod can create, sorted by name.
	Designers []*Designer
	// KeyMaps are the data descriptions the designers reach, each after its base.
	KeyMaps []*KeyMap
	// Variables are the console variables a library can set, sorted by name.
	Variables []*Variable
	// Commands are the console commands, sorted by name.
	Commands []*Variable

	// names holds the name of every class of the dump, entity or not.
	names map[string]bool
}

// Read reads the game dump in dir.
func Read(dir string) (*Game, error) {
	// Read the entity classes and what the entity dump adds to them.
	s, err := readSchema(dir)
	if err != nil {
		return nil, err
	}
	g := &Game{Classes: s.entityClasses(), names: map[string]bool{}}
	for name := range s.classes {
		g.names[name] = true
	}
	if len(g.Classes) == 1 {
		return nil, errors.Errorf("%s holds no entity classes", dir)
	}
	if err := g.readEntities(dir, s); err != nil {
		return nil, err
	}
	return g, g.readConsole(dir)
}

// Files returns every file of the libraries by its path in the repository.
func (g *Game) Files() (map[string][]byte, error) {
	// Write the script libraries, a module of classes and one of the console.
	files := map[string][]byte{}
	for name, funcs := range map[string]template.FuncMap{
		"js/src/entities.ts":         typeScriptFuncs(g),
		"js/src/console.ts":          typeScriptFuncs(g),
		"luau/modlock/entities.luau": luauFuncs(g),
		"luau/modlock/console.luau":  luauFuncs(g),
		"python/modlock/entities.py": pythonFuncs(g),
		"python/modlock/console.py":  pythonFuncs(g),
	} {
		data, err := lang.Render(templates, "templates/"+path.Base(name)+".tmpl", funcs, g)
		if err != nil {
			return nil, errors.Wrap(err, name)
		}
		files[name] = data
	}

	// Write the Go packages.
	return files, g.writeGo(files)
}
