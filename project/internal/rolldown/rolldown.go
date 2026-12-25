// Package rolldown bundles and minifies a script mod for a release with
// Rolldown, which it installs with the Node that runs it.
package rolldown

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/internal/npm"
	"github.com/paralin/modlock/project/internal/diagnostic"
	"github.com/paralin/modlock/python"
	"github.com/pkg/errors"
)

// Version is the Rolldown release that bundles a script mod.
const Version = "1.2.15"

// packages are the packages Rolldown imports at run time, beside its
// platform's binding, at the versions Version asks for.
var packages = map[string]string{
	"rolldown":              Version,
	"@oxc-project/types":    "0.155.0",
	"@rolldown/pluginutils": "1.0.1",
}

// bindings maps each system and architecture to its Rolldown binding.
var bindings = map[string]string{
	"darwin/amd64":  "darwin-x64",
	"darwin/arm64":  "darwin-arm64",
	"linux/amd64":   "linux-x64-gnu",
	"linux/arm64":   "linux-arm64-gnu",
	"windows/amd64": "win32-x64-msvc",
	"windows/arm64": "win32-arm64-msvc",
}

// script bundles a mod with Rolldown on Node.
//
//go:embed rolldown.ts
var script string

// Source is a script to bundle.
type Source struct {
	// Dir is the mod's directory.
	Dir string
	// Entry is the script's path in Dir.
	Entry string
	// Library is the built module that modlock resolves to.
	Library string
	// Styles is the directory whose style sheets the script may import.
	Styles string
}

// Problems are the located errors that keep a script from bundling.
type Problems []*cli.Diagnostic

// Error describes the failure in one line.
func (Problems) Error() string {
	return "the mod does not bundle"
}

// located is one error script reports.
type located struct {
	// Message says what is wrong.
	Message string `json:"message"`
	// File is the source file, or empty for an error with no place.
	File string `json:"file"`
	// Line counts from one.
	Line uint32 `json:"line"`
	// Column counts from zero.
	Column uint32 `json:"column"`
}

// Bundle bundles source and the library into one minified script for QuickJS
// and its version 3 source map, without the sources' content. A script that
// does not bundle fails with Problems, which it prints to output.
func Bundle(ctx context.Context, source Source, output io.Writer) (bundled, sourceMap []byte, err error) {
	// Install Rolldown and Node.
	module, err := install(ctx)
	if err != nil {
		return nil, nil, err
	}
	node, err := python.Node(ctx)
	if err != nil {
		return nil, nil, err
	}

	// Pass the script its options, with a temporary file for the source map.
	mapDir, err := os.MkdirTemp("", "modlock-rolldown-map-")
	if err != nil {
		return nil, nil, errors.Wrap(err, "create source map directory")
	}
	defer os.RemoveAll(mapDir)
	mapOut := filepath.Join(mapDir, "mod.js.map")
	options, err := json.Marshal(map[string]string{
		"rolldown": module,
		"dir":      source.Dir,
		"entry":    source.Entry,
		"library":  source.Library,
		"styles":   source.Styles,
		"mapOut":   mapOut,
	})
	if err != nil {
		return nil, nil, err
	}

	// Run it.
	var stdout, stderr bytes.Buffer
	bundle := exec.CommandContext(ctx, node, "--input-type=module-typescript", "--eval", script, string(options))
	bundle.Dir = source.Dir
	bundle.Stdout = &stdout
	bundle.Stderr = &stderr
	err = bundle.Run()

	// It exits 2 for a script that does not bundle.
	if err == nil {
		sourceMap, _ = os.ReadFile(mapOut)
		return stdout.Bytes(), sourceMap, nil
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 2 {
		return nil, nil, errors.Errorf("run Rolldown: %v: %s", err, stderr.Bytes())
	}
	return nil, nil, readProblems(source.Dir, &stdout, output)
}

// install installs Rolldown with this system's binding and returns the path of
// its module.
func install(ctx context.Context) (string, error) {
	// Choose the binding.
	binding, ok := bindings[runtime.GOOS+"/"+runtime.GOARCH]
	if !ok {
		return "", errors.Errorf("Rolldown publishes no binding for %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	wanted := map[string]string{"@rolldown/binding-" + binding: Version}
	for name, version := range packages {
		wanted[name] = version
	}

	// Install it with the packages it imports.
	modules, err := npm.Modules(ctx, wanted)
	if err != nil {
		return "", errors.Wrap(err, "install Rolldown")
	}
	return filepath.Join(modules, "node_modules", "rolldown", "dist", "index.mjs"), nil
}

// readProblems prints each error the script wrote to stdout and locates it
// against dir.
func readProblems(dir string, stdout io.Reader, output io.Writer) Problems {
	problems := Problems{}
	lines := bufio.NewScanner(stdout)
	for lines.Scan() {
		var found located
		if json.Unmarshal(lines.Bytes(), &found) != nil {
			continue
		}
		problem := &cli.Diagnostic{Message: found.Message, Source: "rolldown"}
		if found.File != "" {
			problem.File = diagnostic.Absolute(dir, found.File)
			problem.Line = found.Line
			problem.Column = found.Column + 1
			_, _ = fmt.Fprintf(output, "%s:%d:%d: ", problem.File, problem.Line, problem.Column)
		}
		problems = append(problems, problem)
		_, _ = fmt.Fprintln(output, found.Message)
	}
	return problems
}
