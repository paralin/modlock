// Command modlock-npm assembles the npm packages of a Modlock release, in the
// layout esbuild uses: one package per system holding that system's command
// line, and @modlock/modlock, which holds the TypeScript library and its
// declarations and a launcher that runs the command line npm installed for
// the system it runs on. @modlock/create starts a mod with npm create @modlock:
//
//	modlock-npm -version v0.2.0 -dist dist -library js/built -out dist/npm
//
// -dist holds the release's command lines, named modlock-<os>-<arch>, and
// -library the built library. Each package goes in its own directory under
// -out, named after the package without its scope, ready for npm publish;
// publish the system packages before @modlock/modlock, which depends on them,
// and @modlock/create after it.
//
// npm refuses the unscoped name modlock as too close to another package's.
// Mods still import modlock: the command line writes the declarations there.
package main

import (
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/paralin/modlock/js"
)

// launcher is @modlock/modlock's bin/modlock.js.
//
//go:embed launcher.js
var launcher []byte

// libraryReadme is @modlock/modlock's README.md.
//
//go:embed modlock.md
var libraryReadme []byte

// creator is @modlock/create's bin/create.js.
//
//go:embed create.js
var creator []byte

// creatorReadme is @modlock/create's README.md.
//
//go:embed create.md
var creatorReadme []byte

// homepage is the page both named packages link to.
const homepage = "https://github.com/paralin/modlock#readme"

// system is one system the release builds the command line for.
type system struct {
	// goos and goarch name it to Go and in the release's file names.
	goos, goarch string
	// os and cpu name it to npm and in the package's name.
	os, cpu string
}

// systems are the systems the release workflow builds.
var systems = []system{
	{"darwin", "arm64", "darwin", "arm64"},
	{"darwin", "amd64", "darwin", "x64"},
	{"linux", "amd64", "linux", "x64"},
	{"linux", "arm64", "linux", "arm64"},
	{"windows", "amd64", "win32", "x64"},
}

func main() {
	// Read the release and the directories from the command line.
	tag := flag.String("version", "", "release tag, such as v0.2.0")
	dist := flag.String("dist", "dist", "directory holding the release's command lines")
	library := flag.String("library", filepath.Join("js", js.Built), "built library directory")
	out := flag.String("out", filepath.Join("dist", "npm"), "directory to write the packages into")
	flag.Parse()
	version, ok := strings.CutPrefix(*tag, "v")
	if !ok {
		fmt.Fprintln(os.Stderr, "modlock-npm: -version names a release tag, such as v0.2.0")
		os.Exit(2)
	}

	// Write the packages.
	if err := assemble(version, *dist, *library, *out); err != nil {
		fmt.Fprintln(os.Stderr, "modlock-npm:", err)
		os.Exit(1)
	}
}

// assemble writes every package of the release at version to out.
func assemble(version, dist, library, out string) error {
	// Read what the packages hold before writing any of them.
	license, err := os.ReadFile("LICENSE")
	if err != nil {
		return err
	}
	files, err := libraryFiles(library)
	if err != nil {
		return err
	}

	// Write a package per system, holding its command line.
	dependencies := map[string]string{}
	for _, s := range systems {
		p, err := s.commandLine(dist)
		if err != nil {
			return err
		}
		if err := p.write(out, version); err != nil {
			return err
		}
		dependencies[p.scoped()] = version
	}

	// Write @modlock/modlock: the library with the launcher.
	files["LICENSE"] = license
	files["README.md"] = libraryReadme
	files["bin/modlock.js"] = launcher
	modlock := &npmPackage{
		name:        "modlock",
		description: "Build, test and publish mods for Deadlock.",
		fields: map[string]any{
			"homepage":             homepage,
			"type":                 "module",
			"types":                "index.d.ts",
			"sideEffects":          false,
			"bin":                  map[string]string{"modlock": "bin/modlock.js"},
			"optionalDependencies": dependencies,
		},
		files: files,
	}
	if err := modlock.write(out, version); err != nil {
		return err
	}

	// Write @modlock/create, which npm create @modlock runs: it depends on
	// this release's @modlock/modlock and starts its modlock new.
	create := &npmPackage{
		name:        "create",
		description: "Start a mod for Deadlock: npm create @modlock",
		fields: map[string]any{
			"homepage":     homepage,
			"type":         "module",
			"bin":          map[string]string{"create-modlock": "bin/create.js"},
			"dependencies": map[string]string{modlock.scoped(): version},
		},
		files: map[string][]byte{
			"LICENSE":       license,
			"README.md":     creatorReadme,
			"bin/create.js": creator,
		},
	}
	return create.write(out, version)
}

// commandLine returns the package that holds s's command line, from the
// release's files in dist.
func (s system) commandLine(dist string) (*npmPackage, error) {
	// Read the command line under its name in the release.
	extension := ""
	if s.goos == "windows" {
		extension = ".exe"
	}
	binary, err := os.ReadFile(filepath.Join(dist, "modlock-"+s.goos+"-"+s.goarch+extension))
	if err != nil {
		return nil, err
	}

	// Install it only on its own system, unpacked so it can run.
	return &npmPackage{
		name:        s.os + "-" + s.cpu,
		description: "The modlock command line for " + s.os + " " + s.cpu + ".",
		fields: map[string]any{
			"os":              []string{s.os},
			"cpu":             []string{s.cpu},
			"preferUnplugged": true,
		},
		files: map[string][]byte{"bin/modlock" + extension: binary},
	}, nil
}

// libraryFiles returns the files a mod imports from the built library in dir,
// by slash path: each declaration, in any directory, and the module it
// declares when the library bundles one. The game's renderer, the layout
// library and the pages stay out, since they have no declarations: a mod never
// imports them.
func libraryFiles(dir string) (map[string][]byte, error) {
	// Read the declarations.
	files, err := js.Declarations(dir)
	if err != nil {
		return nil, err
	}
	if _, ok := files["index.d.ts"]; !ok {
		return nil, fmt.Errorf("%s holds no built library; run go run -tags=library ./cmd/modlock-gen library", dir)
	}

	// Add the module beside each one. A bundle holds the modules that have
	// none of their own.
	for _, name := range slices.Collect(maps.Keys(files)) {
		module := strings.TrimSuffix(name, ".d.ts") + ".js"
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(module)))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		files[module] = data
	}
	return files, nil
}
