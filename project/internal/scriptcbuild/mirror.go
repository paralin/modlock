package scriptcbuild

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/paralin/modlock/js"
	"github.com/paralin/modlock/project/internal/scriptc"
	"github.com/pkg/errors"
)

// mirrorSources copies the program's sources into mirror at their paths
// below the directory that holds them all and the project, lowering each TSX
// file into a TypeScript file. It returns the project's directory in the
// mirror and a replacer that names mirrored files by their sources.
// It says in output when the build must compile every entity class.
func (s Source) mirrorSources(ctx context.Context, mirror string, output io.Writer) (string, *strings.Replacer, error) {
	// List the sources.
	files, packages, err := s.program(ctx)
	if err != nil {
		return "", nil, err
	}

	// Find the directory that holds them and the project.
	project, err := filepath.Abs(s.Dir)
	if err != nil {
		return "", nil, errors.Wrap(err, "mirror the mod's sources")
	}
	root := project
	for _, file := range files {
		for !inDir(file, root) {
			root = filepath.Dir(root)
		}
	}

	// Copy each file, with each WebAssembly module in place of the module it
	// stands in for. A replacer pair maps each lowered or standing-in file back
	// to its source ahead of the pair for the whole mirror.
	standIns := wasmStandIns(files)
	var names []string
	for _, file := range files {
		if standIns[file] {
			continue
		}
		source, err := filepath.Rel(root, file)
		if err != nil {
			return "", nil, errors.Wrap(err, "mirror the mod's sources")
		}
		rel, err := mirrorFile(file, source, mirror)
		if err != nil {
			return "", nil, err
		}
		if rel != source {
			names = append(names, filepath.Join(mirror, rel), file)
		}
	}

	// Locate the project in the mirror.
	rel, err := filepath.Rel(root, project)
	if err != nil {
		return "", nil, errors.Wrap(err, "mirror the mod's sources")
	}
	mirrored := filepath.Join(mirror, rel)

	// Give the entry only the entity classes the sources use.
	trimmed := filepath.Join(mirrored, entryDir, entitiesFile)
	if err := s.trimEntities(slices.Concat(files, packages), trimmed, output); err != nil {
		return "", nil, err
	}
	names = append(names, trimmed, s.entities(), mirror, root)
	return mirrored, strings.NewReplacer(names...), nil
}

// entitiesFile is the name of the library's entity module, and of the copy in
// the entry's directory that holds only what the mod uses.
const entitiesFile = "entities.ts"

// entities returns the path of the library's entity module.
func (s Source) entities() string {
	return filepath.Join(s.Library, js.Scriptc, "js", "src", entitiesFile)
}

// trimEntities writes the library's entity module to target with only what
// files, the program's sources and its packages', use of it. It writes nothing
// when they don't use the module, and names in output the first file whose use
// does not say which classes it takes.
func (s Source) trimEntities(files []string, target string, output io.Writer) error {
	// Find what they use.
	var uses scriptc.EntityUses
	var untraced string
	for _, file := range files {
		if filepath.Ext(file) == ".json" {
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return errors.Wrap(err, "mirror the mod's sources")
		}
		if err := uses.Add(data, strings.HasSuffix(file, ".tsx")); err != nil {
			return errors.Wrapf(err, "prepare %s for scriptc", file)
		}
		if untraced == "" && uses.Untraced() {
			untraced = file
		}
	}
	if !uses.Any() {
		return nil
	}
	if untraced != "" {
		_, _ = fmt.Fprintf(output, "%s uses modlock/entities without naming each class or designer name, so the build compiles every entity class it could mean, which takes far longer\n", untraced)
	}

	// Write the module with that alone.
	module, err := os.ReadFile(s.entities())
	if err != nil {
		return errors.Wrap(err, "read the library's entity classes")
	}
	if module, err = scriptc.TrimEntities(module, &uses); err != nil {
		return errors.Wrap(err, "trim the library's entity classes")
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return errors.Wrap(err, "mirror the mod's sources")
	}
	return errors.Wrap(os.WriteFile(target, module, 0o644), "mirror the mod's sources")
}

// program lists the program's own files and those of the packages it imports,
// which are in node_modules. It leaves out tsgo's own and the library's.
func (s Source) program(ctx context.Context) (files, packages []string, err error) {
	// List every file.
	list := exec.CommandContext(ctx, s.Tsgo, "--project", s.Dir, "--listFilesOnly")
	list.Dir = s.Dir
	listed, err := list.Output()
	if err != nil {
		return nil, nil, errors.Wrap(err, "list the mod's sources")
	}

	// Keep the mod's and its packages'.
	tsgoDir := filepath.Dir(s.Tsgo)
	for line := range strings.Lines(string(listed)) {
		line = strings.TrimSpace(line)
		file := filepath.Clean(filepath.FromSlash(line))
		if line == "" || inDir(file, tsgoDir) {
			continue
		}
		names := strings.Split(file, string(filepath.Separator))
		at := slices.Index(names, "node_modules")
		switch {
		case at < 0:
			files = append(files, file)
		case at+1 < len(names) && names[at+1] != "modlock":
			packages = append(packages, file)
		}
	}
	return files, packages, nil
}

// mirrorFile copies file into mirror at rel, lowering TypeScript, and returns
// the path it has there: a WebAssembly module takes its namesake's, and a
// lowered TSX file loses its x.
func mirrorFile(file, rel, mirror string) (string, error) {
	// Read the file, under the name it stands in for.
	if replaced, ok := wasmReplaced(rel); ok {
		rel = replaced
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return "", errors.Wrap(err, "mirror the mod's sources")
	}

	// Lower TypeScript.
	if lowered(rel) {
		tsx := strings.HasSuffix(rel, ".tsx")
		if data, err = scriptc.Lower(data, tsx); err != nil {
			return "", errors.Wrapf(err, "prepare %s for scriptc", file)
		}
		if tsx {
			rel = strings.TrimSuffix(rel, "x")
		}
	}

	// Write it.
	target := filepath.Join(mirror, rel)
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return "", errors.Wrap(err, "mirror the mod's sources")
	}
	return rel, errors.Wrap(os.WriteFile(target, data, 0o644), "mirror the mod's sources")
}

// lowered reports whether the mirror lowers the source file rel: TypeScript
// code, which may import JSON or hold JSX, and not a declaration file.
func lowered(rel string) bool {
	for _, declaration := range []string{".d.ts", ".d.mts"} {
		if strings.HasSuffix(rel, declaration) {
			return false
		}
	}
	for _, code := range []string{".ts", ".tsx", ".mts"} {
		if strings.HasSuffix(rel, code) {
			return true
		}
	}
	return false
}

// wasmModule marks a module that stands in for its namesake in the scriptc
// build: a.wasm.ts replaces a.ts, and a.wasm.tsx replaces a.tsx. A mod uses
// one to leave code that scriptc cannot compile, such as a test harness, out
// of its WebAssembly build. The QuickJS bundle reaches only what the mod
// imports, so it never holds the stand-in. The stand-in must be in the
// program the project's configuration lists.
const wasmModule = ".wasm"

// wasmReplaced returns the file a WebAssembly module stands in for, and
// whether file is one.
func wasmReplaced(file string) (string, bool) {
	// Only TypeScript code is stood in for, never a declaration file.
	ext := filepath.Ext(file)
	if ext != ".ts" && ext != ".tsx" {
		return "", false
	}
	stem := strings.TrimSuffix(file, ext)
	if !strings.HasSuffix(stem, wasmModule) || strings.HasSuffix(stem, ".d"+wasmModule) {
		return "", false
	}

	// Drop the mark to name the file.
	return strings.TrimSuffix(stem, wasmModule) + ext, true
}

// wasmStandIns returns the files among files that a WebAssembly module
// among them stands in for.
func wasmStandIns(files []string) map[string]bool {
	replaced := map[string]bool{}
	for _, file := range files {
		if original, ok := wasmReplaced(file); ok {
			replaced[original] = true
		}
	}
	return replaced
}

// inDir reports whether path is dir or lies below it.
func inDir(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
