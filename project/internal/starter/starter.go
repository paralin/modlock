// Package starter writes the files a new mod begins with. Every language's
// starter sets the server up, seats each player on a team with a hero, welcomes
// them and answers /hello.
package starter

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/paralin/modlock/src/wasm"
	"github.com/pkg/errors"
)

// ignored are the lines of every mod's .gitignore: its build, and .modlock,
// which holds the generated library and the records play keeps.
const ignored = "/build/\n/.modlock/\n"

// ignoredScript is a script mod's .gitignore, which also leaves out the
// installed library.
const ignoredScript = "/build/\n/node_modules/\n/.modlock/\n"

// Mod is a new mod.
type Mod struct {
	// Language is the language it is written in.
	Language wasm.Manifest_Language
	// Slug is its slug.
	Slug string
	// Name is its display name.
	Name string
	// Extensions are the editor extensions its editor offers.
	Extensions []string
}

// Files returns the files of mod, by slash path, beside its manifest and the
// library.
func Files(mod Mod) (map[string]string, error) {
	// Fill in the sources' names, quoted for their language.
	greeting := "Hello from " + mod.Name + "!"
	quoted := strings.NewReplacer("{{slug}}", mod.Slug, "{{name}}", strconv.Quote(mod.Name), "{{greeting}}", strconv.Quote(greeting))
	script := strings.NewReplacer("{{name}}", scriptString(mod.Name), "{{greeting}}", scriptString(greeting))

	// Choose the language's files.
	var files map[string]string
	switch mod.Language {
	case wasm.Manifest_LANGUAGE_GO:
		files = map[string]string{
			"go.mod":     "module " + goModule(mod.Slug) + "\n\ngo 1.25.0\n",
			"main.go":    quoted.Replace(goMain),
			".gitignore": ignored,
		}
	case wasm.Manifest_LANGUAGE_TYPESCRIPT, wasm.Manifest_LANGUAGE_JAVASCRIPT:
		files = map[string]string{
			ScriptMain(mod.Language): script.Replace(scriptMain),
			"tsconfig.json":          ScriptConfig(mod.Language),
			".gitignore":             ignoredScript,
		}
	case wasm.Manifest_LANGUAGE_LUAU:
		files = map[string]string{
			"main.luau":  quoted.Replace(luauMain),
			".luaurc":    luauConfig,
			".gitignore": ignored,
		}
	case wasm.Manifest_LANGUAGE_PYTHON:
		files = map[string]string{
			"main.py":            quoted.Replace(pythonMain),
			"pyrightconfig.json": pythonConfig,
			".gitignore":         ignored,
		}
	default:
		return nil, errors.Errorf("modlock cannot create %s mods yet", mod.Language)
	}

	// Ask the editor to offer the extensions.
	recommended, err := json.MarshalIndent(map[string][]string{"recommendations": mod.Extensions}, "", "  ")
	if err != nil {
		return nil, err
	}
	files[".vscode/extensions.json"] = string(recommended) + "\n"
	return files, nil
}

// goModule returns the module path of a new Go mod named slug. Go keeps
// paths without a dot for its standard library and refuses a module named
// after one of its packages, such as go or net, so the path gets a prefix no
// standard package has.
func goModule(slug string) string {
	return "mods/" + slug
}

// scriptString quotes text as a single-quoted JavaScript string.
func scriptString(text string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`, "\n", `\n`).Replace(text) + "'"
}
