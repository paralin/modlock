package scriptcbuild

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/paralin/modlock/internal/scriptc"
	"github.com/paralin/modlock/js"
	"github.com/pkg/errors"
)

// entryDir is the directory of the build's entry within the mirrored project.
const entryDir = ".scriptc"

// entrySource is the build's entry. It loads the library's scriptc module,
// which binds the host callbacks, before the mod's main module, so the main
// module's top level can call the host, and exports the library's event
// dispatch, since scriptc exports only functions the entry declares.
const entrySource = `import { event as dispatch } from 'modlock/scriptc'
import '../%s'

export function event(size: number): Uint8Array {
  return dispatch(size)
}
`

// tsConfig is the TypeScript configuration of the scriptc build. It extends the
// project's, compiles only the entry and what it imports, and maps the library
// and the protobuf runtime to their TypeScript source, which scriptc compiles
// with the mod in place of their bundles and declarations.
type tsConfig struct {
	// Extends is the project's configuration, if it has one.
	Extends string `json:"extends,omitempty"`
	// Files is the entry alone.
	Files []string `json:"files"`
	// Include is empty, so the project's include adds no files.
	Include []string `json:"include"`
	// CompilerOptions are the options the build sets over the project's.
	CompilerOptions struct {
		// NoUncheckedIndexedAccess is off: the one program spans the
		// protobuf runtime, written without it.
		NoUncheckedIndexedAccess bool `json:"noUncheckedIndexedAccess"`
		// NoUnusedLocals is off: a trimmed entity module keeps imports that
		// only the declarations left out of it used.
		NoUnusedLocals bool `json:"noUnusedLocals"`
		// Paths map the library and the protobuf runtime to their source.
		Paths map[string][]string `json:"paths"`
	} `json:"compilerOptions"`
}

// writeEntry writes the build's entry, its profile and its configuration into
// dir. own are the project's own path mappings.
func (s Source) writeEntry(dir string, own map[string][]string) error {
	// Write the entry, which loads the project's main module.
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return errors.Wrap(err, "write the scriptc entry")
	}
	entry := fmt.Appendf(nil, entrySource, s.Entry)
	if err := os.WriteFile(filepath.Join(dir, "entry.ts"), entry, 0o644); err != nil {
		return errors.Wrap(err, "write the scriptc entry")
	}

	// Write the profile and the configuration that build it.
	if err := os.WriteFile(filepath.Join(dir, "profile.json"), scriptc.Profile("entry.ts"), 0o644); err != nil {
		return errors.Wrap(err, "write the scriptc profile")
	}
	if err := s.writeConfig(dir, own); err != nil {
		return errors.Wrap(err, "write the scriptc configuration")
	}
	return nil
}

// writeConfig writes the scriptc build's TypeScript configuration into dir,
// mapping the library to its source and keeping own, the project's path
// mappings, which name files of the mirrored project. A project that maps the
// library to its own source keeps its mappings for every library module, so the
// program holds one library rather than a second copy; its program must then
// include the library's scriptc.ts, which the entry imports.
func (s Source) writeConfig(dir string, own map[string][]string) error {
	// Extend the project's configuration, if it has one.
	config := tsConfig{Files: []string{"entry.ts"}, Include: []string{}}
	if project := filepath.Join(s.Dir, "tsconfig.json"); isFile(project) {
		config.Extends = filepath.ToSlash(project)
	}

	// Map the library and the protobuf runtime to their source. The runtime
	// exports each well-known type as google/protobuf/<name>, from a source
	// file named <name>.pb.ts, so those take their own, longer pattern.
	source := filepath.Join(s.Library, js.Scriptc)
	index := filepath.Join(source, "js", "src", "index.ts")
	entities := s.entities()
	if trimmed := filepath.Join(dir, entitiesFile); isFile(trimmed) {
		entities = trimmed
	}
	protobuf := filepath.Join(source, js.ScriptcProtobuf)
	config.CompilerOptions.Paths = map[string][]string{}
	for name, targets := range own {
		config.CompilerOptions.Paths[name] = targets
	}
	_, ownLibrary := own["modlock"]
	for name, targets := range map[string][]string{
		"modlock":                                   {index},
		"modlock/jsx-runtime":                       {index},
		"modlock/entities":                          {entities},
		"modlock/console":                           {filepath.Join(source, "js", "src", "console.ts")},
		"modlock/kit":                               {filepath.Join(source, "js", "src", "kit", "index.ts")},
		"modlock/scriptc":                           {filepath.Join(source, "js", "src", "scriptc.ts")},
		"@aptre/protobuf-es-lite":                   {filepath.Join(protobuf, "index.ts")},
		"@aptre/protobuf-es-lite/*":                 {filepath.Join(protobuf, "*.ts")},
		"@aptre/protobuf-es-lite/google/protobuf/*": {filepath.Join(protobuf, "google", "protobuf", "*.pb.ts")},
	} {
		if ownLibrary && isLibrary(name) {
			continue
		}
		config.CompilerOptions.Paths[name] = targets
	}

	// Write it.
	data, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "tsconfig.json"), data, 0o644)
}

// projectPaths returns the project's own path mappings, such as one that
// stands a file in for a package, with their targets in the mirrored project
// at mirror. The protobuf runtime's mappings are the build's, and so are the
// library's unless the project maps the library to TypeScript source, as the
// library's own tests do; a mod maps it to the installed declarations.
func (s Source) projectPaths(ctx context.Context, mirror string) (map[string][]string, error) {
	// Read the project's configuration as tsgo resolves it.
	show := exec.CommandContext(ctx, s.Tsgo, "--project", s.Dir, "--showConfig")
	show.Dir = s.Dir
	shown, err := show.Output()
	if err != nil {
		return nil, errors.Wrap(err, "read the project's configuration")
	}
	var config struct {
		CompilerOptions struct {
			Paths map[string][]string `json:"paths"`
		} `json:"compilerOptions"`
	}
	if err := json.Unmarshal(shown, &config); err != nil {
		return nil, errors.Wrap(err, "read the project's configuration")
	}

	// Keep the mappings the build does not make, aimed at the mirror.
	library := config.CompilerOptions.Paths["modlock"]
	fromSource := len(library) != 0 && !slices.ContainsFunc(library, func(target string) bool {
		return !strings.HasSuffix(target, ".ts") || strings.HasSuffix(target, ".d.ts")
	})
	own := map[string][]string{}
	for name, targets := range config.CompilerOptions.Paths {
		if (isLibrary(name) && !fromSource) || strings.HasPrefix(name, "@aptre/protobuf-es-lite") {
			continue
		}
		for _, target := range targets {
			own[name] = append(own[name], filepath.Join(mirror, filepath.FromSlash(target)))
		}
	}
	return own, nil
}

// isLibrary reports whether the module name names the library or one of its
// modules.
func isLibrary(name string) bool {
	return name == "modlock" || strings.HasPrefix(name, "modlock/")
}

// isFile reports whether path names a file.
func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
