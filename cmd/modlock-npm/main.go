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
	"encoding/json"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/paralin/modlock/js"
	"github.com/pkg/errors"
)

// launcher is @modlock/modlock's bin/modlock.js.
//
//go:embed launcher.js
var launcher []byte

// creator is @modlock/create's bin/create.js.
//
//go:embed create.js
var creator []byte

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

// homepage is the packages' page on GitHub.
const homepage = "https://github.com/paralin/modlock#readme"

// libraryReadme is @modlock/modlock's README.md.
const libraryReadme = "# modlock\n\nBuild, test and publish mods for Deadlock. This package installs the\n`modlock` command line and the TypeScript library mods import:\n\n```sh\nnpm install --save-dev @modlock/modlock\nnpx modlock new my-mod\n```\n\nSee https://github.com/paralin/modlock for the guide.\n"

// creatorReadme is @modlock/create's README.md.
const creatorReadme = "# @modlock/create\n\nStart a mod for Deadlock:\n\n```sh\nnpm create @modlock@latest\n```\n\nIt asks for the mod's name and language, as `modlock new` does. See\nhttps://github.com/paralin/modlock for the guide.\n"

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
	// Write a package per system, holding its command line.
	dependencies := map[string]string{}
	for _, s := range systems {
		name, suffix := s.os+"-"+s.cpu, ""
		if s.goos == "windows" {
			suffix = ".exe"
		}
		dependencies["@modlock/"+name] = version
		release := filepath.Join(dist, "modlock-"+s.goos+"-"+s.goarch+suffix)
		if err := writePackage(out, name, version, map[string]any{
			"description":     "The modlock command line for " + s.os + " " + s.cpu + ".",
			"os":              []string{s.os},
			"cpu":             []string{s.cpu},
			"preferUnplugged": true,
		}, map[string]string{"bin/modlock" + suffix: release}, nil); err != nil {
			return err
		}
	}

	// Collect the library's modules and declarations. The game's renderer
	// and layout library stay out, since a mod never imports them.
	files := map[string]string{"LICENSE": "LICENSE"}
	entries, err := os.ReadDir(library)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		module := strings.HasSuffix(name, ".js") || strings.HasSuffix(name, ".d.ts")
		if module && !entry.IsDir() && name != js.Renderer && name != js.LayoutLibrary {
			files[name] = filepath.Join(library, name)
		}
	}
	if files["index.d.ts"] == "" {
		return errors.Errorf("%s holds no built library; run go run -tags=library ./cmd/modlock-gen library", library)
	}

	// Write @modlock/modlock: the library with the launcher.
	if err := writePackage(out, "modlock", version, map[string]any{
		"description":          "Build, test and publish mods for Deadlock.",
		"homepage":             homepage,
		"type":                 "module",
		"types":                "index.d.ts",
		"sideEffects":          false,
		"bin":                  map[string]string{"modlock": "bin/modlock.js"},
		"optionalDependencies": dependencies,
	}, files, map[string][]byte{"README.md": []byte(libraryReadme), "bin/modlock.js": launcher}); err != nil {
		return err
	}

	// Write @modlock/create, which npm create @modlock runs: it depends on
	// this release's @modlock/modlock and starts its modlock new.
	return writePackage(out, "create", version, map[string]any{
		"description":  "Start a mod for Deadlock: npm create @modlock",
		"homepage":     homepage,
		"type":         "module",
		"bin":          map[string]string{"create-modlock": "bin/create.js"},
		"dependencies": map[string]string{"@modlock/modlock": version},
	}, map[string]string{"LICENSE": "LICENSE"}, map[string][]byte{"README.md": []byte(creatorReadme), "bin/create.js": creator})
}

// writePackage writes the package @modlock/<name> to its directory under out.
// It completes manifest with the fields every package shares. copies maps paths
// in the package to the files copied there, and contents maps paths to what
// they hold. Files in bin are executable.
func writePackage(out, name, version string, manifest map[string]any, copies map[string]string, contents map[string][]byte) error {
	// Encode the manifest.
	manifest["name"] = "@modlock/" + name
	manifest["version"] = version
	manifest["license"] = "MIT"
	manifest["repository"] = map[string]string{"type": "git", "url": "git+https://github.com/paralin/modlock.git"}
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}

	// Gather the package's files.
	files := map[string][]byte{"package.json": append(data, '\n')}
	maps.Copy(files, contents)
	for path, source := range copies {
		if files[path], err = os.ReadFile(source); err != nil {
			return err
		}
	}

	// Write them.
	dir := filepath.Join(out, name)
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		return err
	}
	for path, data := range files {
		mode := os.FileMode(0o644)
		if strings.HasPrefix(path, "bin/") {
			mode = 0o755
		}
		if err := os.WriteFile(filepath.Join(dir, path), data, mode); err != nil {
			return err
		}
	}
	return nil
}
