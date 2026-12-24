package emit

import (
	"context"
	"fmt"
	"os"

	"github.com/paralin/modlock/cmd/modlock-gen/schema"
	"github.com/paralin/modlock/src/wasm/sdk"
	"github.com/pkg/errors"
)

// The handwritten parts of the Luau and Python libraries, which their generated
// modules end with.
const (
	luauLibrary   = "luau/library.luau"
	pythonLibrary = "python/library.py"
)

// Generate compiles the schema in the current directory, the repository root,
// and returns every file it generates by its path.
func Generate(ctx context.Context) (map[string][]byte, error) {
	s, err := schema.Load(ctx, ".")
	if err != nil {
		return nil, err
	}
	return generate(s)
}

// generate returns every file s generates, by its path.
func generate(s *schema.Schema) (map[string][]byte, error) {
	// Read the handwritten parts.
	luau, err := os.ReadFile(luauLibrary)
	if err != nil {
		return nil, err
	}
	python, err := os.ReadFile(pythonLibrary)
	if err != nil {
		return nil, err
	}
	luauUIParts, err := readParts("luau/ui/%s.luau")
	if err != nil {
		return nil, err
	}
	pythonUIParts, err := readParts("python/ui/%s.py")
	if err != nil {
		return nil, err
	}

	// Write each file.
	files := map[string][]byte{}
	for name, write := range map[string]func(*schema.Schema) ([]byte, error){
		// The host, the renderer and the command line.
		"src/wasm/host_service.gen.h": WriteCpp,
		"src/wasm/rules.gen.h":        writeCppRules,
		"src/wasm/reports.gen.h":      writeCppReports,
		"panorama/src/gen/names.ts":   writeNames(sdk.Side_RENDERER),
		"panorama/src/gen/reports.ts": writeReports,
		"internal/rules/rules.gen.go": writeGoRules,

		// The mod libraries and their reference.
		"mod/host.gen.go":                      WriteGo,
		"js/src/host.gen.ts":                   WriteTypeScript,
		"luau/modlock/init.luau":               func(s *schema.Schema) ([]byte, error) { return WriteLuau(s, string(luau)) },
		"python/modlock/__init__.py":           func(s *schema.Schema) ([]byte, error) { return WritePython(s, string(python)) },
		"mod/events.gen.go":                    writeGoEvents,
		"mod/ui/rules.gen.go":                  writeGuestRules("guest-rules.go.tmpl", goGuest),
		"mod/ui/elements.gen.go":               writeGoInterface,
		"js/src/rules.gen.ts":                  writeNames(sdk.Side_GUEST),
		"js/src/ui/types.gen.ts":               writeTypeScriptTypes,
		"js/src/ui/encode.gen.ts":              writeTypeScriptEncoders,
		"luau/modlock/ui.luau":                 writeScriptUI("ui.luau.tmpl", "luau", luauUI, luauUIParts),
		"luau/modlock/rules.luau":              writeGuestRules("rules.luau.tmpl", luauGuest),
		"python/modlock/ui.py":                 writeScriptUI("ui.py.tmpl", "python", pythonUI, pythonUIParts),
		"python/modlock/rules.py":              writeGuestRules("rules.py.tmpl", pythonGuest),
		"mod/bits.go":                          writeGoBits,
		"mod/heroes.gen.go":                    writeGoHeroes,
		"mod/theme/theme.go":                   writeGoTheme,
		"js/src/events.gen.ts":                 writeTypeScriptEvents,
		"js/src/handlers.gen.ts":               writeTypeScriptHandlers,
		"js/src/bits.ts":                       writeTypeScriptBits,
		"js/src/heroes.gen.ts":                 writeTypeScriptHeroes,
		"js/src/theme.ts":                      writeTypeScriptTheme,
		"luau/modlock/theme.luau":              writeLuauTheme,
		"python/modlock/theme.py":              writePythonTheme,
		"python/modlock/hero_table.py":         writePythonHeroes,
		"docs/content/reference/sdk-types.mdx": WriteReference,

		// The cases that hold the mod libraries to one encoding.
		"js/test/conformance.gen.ts":       writeConformance("conformance.ts.tmpl", "typescript", inTypeScript),
		"mod/ui/conformance.gen_test.go":   writeConformance("conformance.go.tmpl", "go", inGo),
		"luau/test/conformance.luau":       writeConformance("conformance.luau.tmpl", "luau", inLuau),
		"python/test/conformance_cases.py": writeConformance("conformance.py.tmpl", "python", inPython),
	} {
		if files[name], err = write(s); err != nil {
			return nil, errors.Wrap(err, name)
		}
	}
	return files, nil
}

// readParts returns the handwritten parts of an interface module, whose files are
// named as format gives them.
func readParts(format string) ([]string, error) {
	parts := make([]string, len(scriptParts))
	for i, name := range scriptParts {
		part, err := os.ReadFile(fmt.Sprintf(format, name))
		if err != nil {
			return nil, err
		}
		parts[i] = string(part)
	}
	return parts, nil
}
