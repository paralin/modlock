// Package js builds the modlock library that TypeScript and JavaScript mods
// import: one ES module holding the calls into the game and its protobuf
// runtime, the entity classes, the console and the game-mode kit as modules
// that import the first, and their declarations. Beside them it keeps the
// library's TypeScript source and the protobuf runtime's, which scriptc
// compiles with a mod. It also bundles the renderer that draws mods'
// interfaces in the player's game, the preview page that draws them in a
// browser, and Modlock Studio's page.
//
// A script project installs only the declarations, so editors and the type
// checker see one modlock package and neither compiler mistakes it for an
// npm dependency; each compiler resolves modlock to its own copy here.
//
// Library builds from the Modlock source when it is on disk: a checkout, or
// the module cache of the build that links this package. A release build has
// no source on disk and carries the library it was built with.
package js

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/paralin/modlock/internal/dist"
	"github.com/paralin/modlock/internal/toolchain"
	"github.com/pkg/errors"

	// Keep the library's TypeScript inputs when a consumer runs go mod vendor.
	_ "github.com/paralin/modlock/cli"
	_ "github.com/paralin/modlock/internal/studio"
	_ "github.com/paralin/modlock/mod/spot"
	_ "github.com/paralin/modlock/panorama"
	_ "github.com/paralin/modlock/src/wasm"
)

// Built is the directory under js that the release build fills with the
// built library before it builds the command line, which embeds it.
const Built = "built"

// built holds the library a release build embeds; in any other build it holds
// only the directory's .gitignore.
//
//go:embed all:built
var built embed.FS

// Sources holds the library's whole TypeScript source, so a Go module that
// vendors Modlock keeps the library at the version it pins: its type checker
// can resolve modlock to src/index.ts, and its browser pages can import a
// module such as the HUD kit's tokens beside their own TypeScript. The
// protobuf messages the source imports are vendored with their own packages.
//
//go:embed src
var Sources embed.FS

// Renderer is the built renderer's file name, which a client content package
// installs as scripts/modlock/ui.js beside the layout in panorama/layout. It
// is not ui.js, since the library's declarations include ui.d.ts: a mod that
// imported modlock/ui would type check and then run the renderer on the
// server.
const Renderer = "renderer.js"

// LayoutLibrary is the built library a mod's layout script includes to read
// its data and routes, which a client content package installs as
// scripts/modlock/layout.js beside the renderer. Its bundle defines the global
// Modlock.
const LayoutLibrary = "layout.js"

// Preview is the directory of the built library that holds the preview page
// modlock dev serves.
const Preview = "preview"

// Worker is the built library's entry for a script a mod's worker runs,
// which the script imports as modlock/worker. It binds the host itself and
// leaves out the mod's event handlers, so a worker answers only requests.
const Worker = "worker.js"

// Kit is the directory of the built library that holds the game-mode kit,
// which mods import as modlock/kit, and its declarations.
const Kit = "kit"

// Studio is the directory of the built library that holds Modlock Studio's
// page, which modlock studio serves.
const Studio = "studio"

// packages are the npm packages the bundles include, by name: the protobuf
// runtime, and those of Studio's page at the versions the repository's
// package.json pins for type checking.
var packages = map[string]string{
	protobufPackage: protobufVersion,
	"react":         "19.2.0",
	"react-dom":     "19.2.0",
	"scheduler":     "0.27.0",
	"three":         "0.186.1",
}

// jsxRuntime and jsxTypes are the library's JSX runtime, which the compiler
// and the bundler import as modlock/jsx-runtime.
const (
	jsxRuntime = "export { Fragment, jsx, jsxs } from './index.js'\n"
	jsxTypes   = "export { Fragment, JSX, jsx, jsxs } from './index.js'\n"
)

// Scriptc is the directory of the built library that holds the source scriptc
// compiles: the library under js/src and the generated messages it imports,
// as in the Modlock source, and the protobuf runtime under protobuf-es-lite.
const Scriptc = "scriptc"

// ScriptcProtobuf is the protobuf runtime's source directory under Scriptc.
const ScriptcProtobuf = "protobuf-es-lite"

// modulePath is the Modlock module path.
const modulePath = "github.com/paralin/modlock"

// protobufPackage is the npm package of the protobuf runtime.
const protobufPackage = "@aptre/protobuf-es-lite"

// protobufVersion is the protobuf runtime the library bundles.
const protobufVersion = "1.2.6"

// banner is the legal comment that every bundle keeps for the protobuf
// runtime it includes.
const banner = "/*! Includes protobuf-es-lite under the Apache License 2.0: https://www.apache.org/licenses/LICENSE-2.0 */"

// sources are the paths under the Modlock source that Build reads. Under the
// message roots it reads only the generated TypeScript messages.
var sources = append([]string{"js/src", "js/tsconfig.json", "panorama/src", "panorama/browser", "internal/studio/web", "internal/studio/studio.pb.ts"}, messageRoots...)

// reachable gathers the declarations under declared that a mod can import and
// every declaration they import, refusing an import of what a project will not
// have, such as a generated message.
func reachable(declared fs.FS) (map[string][]byte, error) {
	// Start from the modules a mod can import: the library's own and the kit's.
	var pending []string
	for _, pattern := range []string{"*.d.ts", Kit + "/*.d.ts"} {
		names, err := fs.Glob(declared, pattern)
		if err != nil {
			return nil, err
		}
		pending = append(pending, names...)
	}

	// Gather them and every declaration they import.
	files := map[string][]byte{}
	for len(pending) != 0 {
		name := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if files[name] != nil {
			continue
		}
		data, err := fs.ReadFile(declared, name)
		if err != nil {
			return nil, err
		}
		files[name] = data
		for _, match := range declaredImport.FindAllSubmatch(data, -1) {
			imported := path.Join(path.Dir(name), string(match[1]))
			if !fs.ValidPath(imported) {
				return nil, errors.Errorf("declare the library: %s imports %s, which the installed library lacks; declare its public types in the module", name, match[1])
			}
			pending = append(pending, imported+".d.ts")
		}
	}
	return files, nil
}

// declaredImport matches a declaration's import of a module by its path,
// capturing the path without its .js extension.
var declaredImport = regexp.MustCompile(`(?:from|import\()\s*['"](\.\.?/[^'"]*?)(?:\.js)?['"]`)

// messageRoots are the directories whose generated messages the library and
// renderer import.
var messageRoots = []string{"src", "cli", "publish", "mod/spot"}

// isMessage reports whether name is a generated TypeScript message under one
// of the message roots.
func isMessage(name string) bool {
	return strings.HasSuffix(name, ".pb.ts") && underMessageRoot(name)
}

// underMessageRoot reports whether name lies under one of the message roots.
func underMessageRoot(name string) bool {
	return slices.ContainsFunc(messageRoots, func(root string) bool { return strings.HasPrefix(name, root+"/") })
}

// pageFiles are the pages' files that Build copies as they are, by their
// paths under the source and the built library.
var pageFiles = map[string]string{
	"panorama/browser/index.html":    Preview + "/index.html",
	"panorama/browser/preview.css":   Preview + "/preview.css",
	"panorama/browser/panels.css":    Preview + "/panels.css",
	"internal/studio/web/index.html": Studio + "/index.html",
	"internal/studio/web/studio.css": Studio + "/studio.css",
}

// bundle is one script of the built library, bundled from one entry point.
type bundle struct {
	// name is the script's path in the built library.
	name string
	// entry is its entry point under the source.
	entry string
	// options are how its bundle differs from the others.
	options api.BuildOptions
}

// module returns the options of a library module, which leaves out the
// modules named external.
func module(external ...string) api.BuildOptions {
	return api.BuildOptions{Format: api.FormatESModule, Target: api.ES2023, External: external}
}

// layoutOptions are the options of the layout library.
var layoutOptions = api.BuildOptions{Format: api.FormatIIFE, GlobalName: "Modlock", Target: api.ES2020, MinifySyntax: true}

// bundles are the library, the worker entry, the entity classes, the console,
// the game-mode kit, the renderer, the layout library and the pages, which run
// the layout library as well.
var bundles = []bundle{
	{"index.js", "js/src/quickjs.ts", module()},
	{Worker, "js/src/worker.ts", module()},
	{"entities.js", "js/src/entities.ts", module("modlock")},
	{"console.js", "js/src/console.ts", module("modlock")},
	{Kit + "/index.js", "js/src/kit/index.ts", module("modlock")},
	{Renderer, "panorama/src/main.ts", api.BuildOptions{Format: api.FormatIIFE, Target: api.ES2020, MinifyWhitespace: true, MinifyIdentifiers: true, MinifySyntax: true}},
	{LayoutLibrary, "panorama/src/layout.ts", layoutOptions},
	{Preview + "/" + LayoutLibrary, "panorama/src/layout.ts", layoutOptions},
	{Preview + "/preview.js", "panorama/browser/preview.ts", api.BuildOptions{Format: api.FormatIIFE, Target: api.ES2022, MinifySyntax: true}},
	{Studio + "/studio.js", "internal/studio/web/main.tsx", api.BuildOptions{
		Format: api.FormatIIFE, Target: api.ES2022,
		JSX: api.JSXAutomatic, Define: map[string]string{"process.env.NODE_ENV": `"production"`},
		MinifyWhitespace: true, MinifyIdentifiers: true, MinifySyntax: true,
	}},
}

// build bundles the script from the sources laid out in scratch.
func (b bundle) build(scratch string) ([]byte, error) {
	// Bundle it for the engines that run it, keeping the legal comment.
	options := b.options
	options.EntryPoints = []string{b.entry}
	options.AbsWorkingDir = scratch
	options.Bundle = true
	options.Platform = api.PlatformBrowser
	options.Banner = map[string]string{"js": banner}
	options.LogLevel = api.LogLevelSilent

	// Report every error of a failed bundle.
	result := api.Build(options)
	if len(result.Errors) != 0 {
		messages := api.FormatMessages(result.Errors, api.FormatMessagesOptions{Kind: api.ErrorMessage})
		return nil, errors.Errorf("bundle %s: %s", b.name, strings.Join(messages, ""))
	}
	return result.OutputFiles[0].Contents, nil
}

// Library returns a directory holding the built library and renderer: one
// built from the Modlock source when it is on disk, or else the one this build
// embeds, placed in the user cache the first time.
func Library(ctx context.Context) (string, error) {
	if source := Source(); source != "" {
		return buildCached(ctx, source)
	}
	if _, err := fs.Stat(built, path.Join(Built, Renderer)); err == nil {
		return installEmbedded()
	}
	return "", errors.New("this modlock build has neither a built-in library nor the Modlock source; download a Modlock release or build it from a Modlock checkout")
}

// installEmbedded copies the embedded library into the user cache, keyed by
// its contents, the first time.
func installEmbedded() (string, error) {
	// Name the cache directory by the embedded files.
	library, err := fs.Sub(built, Built)
	if err != nil {
		return "", err
	}
	sum := sha256.New()
	err = fs.WalkDir(library, ".", func(name string, entry fs.DirEntry, err error) error {
		// Hash each file's name and bytes, except the marker.
		if err != nil || entry.IsDir() || name == ".gitignore" {
			return err
		}
		data, err := fs.ReadFile(library, name)
		if err != nil {
			return err
		}
		_, _ = io.WriteString(sum, name+"\x00")
		_, _ = sum.Write(data)
		return nil
	})
	if err != nil {
		return "", errors.Wrap(err, "read the built-in modlock library")
	}

	// Copy the files into place whole.
	dir, err := dist.Cache("library", "built-"+hex.EncodeToString(sum.Sum(nil))[:16])
	if err != nil {
		return "", err
	}
	if err := dist.Install(dir, func(staging string) error { return os.CopyFS(staging, library) }); err != nil {
		return "", errors.Wrap(err, "install the built-in modlock library")
	}
	return dir, nil
}

// Source returns the root of the Modlock source on disk, or empty when this
// build has none: the checkout or module cache directory this package was
// compiled from, or else the module cache entry of the linked version.
func Source() string {
	// Gather where the source could be, the compiled checkout first.
	var candidates []string
	if _, file, _, ok := runtime.Caller(0); ok && filepath.IsAbs(file) {
		candidates = append(candidates, filepath.Dir(filepath.Dir(file)))
	}
	if version := moduleVersion(); version != "" {
		candidates = append(candidates, filepath.Join(moduleCache(), filepath.FromSlash(modulePath)+"@"+version))
	}

	// Take the first that holds the library's entry point.
	for _, dir := range candidates {
		if _, err := os.Stat(filepath.Join(dir, "js", "src", "index.ts")); err == nil {
			return dir
		}
	}
	return ""
}

// moduleVersion returns the version of Modlock linked into this build, or
// empty for a build of a checkout.
func moduleVersion() string {
	// Read the build's module list.
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}

	// Find Modlock as the main module or an unreplaced dependency.
	version := ""
	if info.Main.Path == modulePath {
		version = info.Main.Version
	}
	for _, dep := range info.Deps {
		if dep.Path == modulePath && dep.Replace == nil {
			version = dep.Version
		}
	}
	if version == "(devel)" {
		return ""
	}
	return version
}

// moduleCache returns the Go module cache directory.
func moduleCache() string {
	if dir := os.Getenv("GOMODCACHE"); dir != "" {
		return dir
	}
	gopath, _, _ := strings.Cut(os.Getenv("GOPATH"), string(filepath.ListSeparator))
	if gopath == "" {
		home, _ := os.UserHomeDir()
		gopath = filepath.Join(home, "go")
	}
	return filepath.Join(gopath, "pkg", "mod")
}

// builder is this file under the Modlock source. It holds Build, so its text
// keys the cache and a change to the build rebuilds every cached library.
const builder = "js/library.go"

// buildCached returns the library built from source, keyed by the sources
// and the builder, building it the first time.
func buildCached(ctx context.Context, source string) (string, error) {
	// Hash the builder, the pinned tools and the sources.
	code, err := os.ReadFile(filepath.Join(source, filepath.FromSlash(builder)))
	if err != nil {
		return "", err
	}
	sum := sha256.New()
	_, _ = sum.Write(code)
	_, _ = io.WriteString(sum, "\x00"+protobufVersion+"\x00"+toolchain.TsgoVersion+"\x00")
	err = walkSources(source, func(name string, data []byte) error {
		_, _ = io.WriteString(sum, name+"\x00")
		_, _ = sum.Write(data)
		return nil
	})
	if err != nil {
		return "", err
	}

	// Build into the directory the hash names, the first time.
	dir, err := dist.Cache("library", "src-"+hex.EncodeToString(sum.Sum(nil))[:16])
	if err != nil {
		return "", err
	}
	if err := dist.Install(dir, func(staging string) error { return Build(ctx, source, staging) }); err != nil {
		return "", errors.Wrap(err, "build the modlock library")
	}
	return dir, nil
}

// walkSources calls visit with each source file Build reads, by its slash
// path under source, in a stable order.
func walkSources(source string, visit func(name string, data []byte) error) error {
	root := os.DirFS(source)
	for _, top := range sources {
		err := fs.WalkDir(root, top, func(name string, entry fs.DirEntry, err error) error {
			// Skip directories, tests and everything beside the messages.
			if err != nil || entry.IsDir() {
				return err
			}
			if strings.HasSuffix(name, ".test.ts") || (underMessageRoot(name) && !isMessage(name)) {
				return nil
			}
			data, err := fs.ReadFile(root, name)
			if err != nil {
				return err
			}
			return visit(name, data)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// Build builds the library and renderer from the Modlock source into out.
func Build(ctx context.Context, source, out string) error {
	// Lay the sources out beside the packages they import.
	scratch, err := os.MkdirTemp("", "modlock-library-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(scratch)
	err = walkSources(source, func(name string, data []byte) error {
		return write(filepath.Join(scratch, filepath.FromSlash(name)), data)
	})
	if err != nil {
		return err
	}
	for name, version := range packages {
		dir, err := toolchain.Package(ctx, name, version)
		if err != nil {
			return err
		}
		if err := os.CopyFS(filepath.Join(scratch, "node_modules", filepath.FromSlash(name)), os.DirFS(dir)); err != nil {
			return err
		}
	}

	// Write the declarations, the bundles and the pages' own files.
	files, err := declare(ctx, scratch)
	if err != nil {
		return err
	}
	for _, bundle := range bundles {
		if files[bundle.name], err = bundle.build(scratch); err != nil {
			return err
		}
	}
	for from, to := range pageFiles {
		if files[to], err = os.ReadFile(filepath.Join(scratch, filepath.FromSlash(from))); err != nil {
			return err
		}
	}
	for name, data := range files {
		if err := write(filepath.Join(out, filepath.FromSlash(name)), data); err != nil {
			return err
		}
	}

	// Keep the library's source and the protobuf runtime's for scriptc.
	err = walkSources(source, func(name string, data []byte) error {
		if !strings.HasPrefix(name, "js/src/") && !isMessage(name) {
			return nil
		}
		return write(filepath.Join(out, Scriptc, filepath.FromSlash(name)), data)
	})
	if err != nil {
		return err
	}
	runtime := filepath.Join(scratch, "node_modules", filepath.FromSlash(protobufPackage), "src")
	return os.CopyFS(filepath.Join(out, Scriptc, ScriptcProtobuf), os.DirFS(runtime))
}

// declare type checks the library laid out in scratch and returns its
// declarations and JSX runtime, by their paths in the built library.
func declare(ctx context.Context, scratch string) (map[string][]byte, error) {
	// Emit the declarations.
	tsgo, err := toolchain.Tsgo(ctx)
	if err != nil {
		return nil, err
	}
	types := filepath.Join(scratch, "types")
	check := exec.CommandContext(ctx, tsgo, "--project", filepath.Join(scratch, "js", "tsconfig.json"), "--outDir", types)
	if output, err := check.CombinedOutput(); err != nil {
		return nil, errors.Errorf("declare the library: %s", output)
	}

	// Gather the library's and kit's declarations and everything they import.
	files, err := reachable(os.DirFS(filepath.Join(types, "js", "src")))
	if err != nil {
		return nil, err
	}
	files["jsx-runtime.js"] = []byte(jsxRuntime)
	files["jsx-runtime.d.ts"] = []byte(jsxTypes)

	// Reference the globals, which the compiler does not emit, from the index.
	if files["globals.d.ts"], err = os.ReadFile(filepath.Join(scratch, "js", "src", "globals.d.ts")); err != nil {
		return nil, err
	}
	files["index.d.ts"] = append([]byte("/// <reference path=\"./globals.d.ts\" />\n"), files["index.d.ts"]...)
	return files, nil
}

// write writes data to a new file at name, creating its directory.
func write(name string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	return os.WriteFile(name, data, 0o644)
}

// Declarations returns every TypeScript declaration file (.d.ts) in library
// outside the scriptc sources, keyed by slash path.
func Declarations(library string) (map[string][]byte, error) {
	// Walk the library outside scriptc and read every .d.ts file.
	files := map[string][]byte{}
	root := os.DirFS(library)
	err := fs.WalkDir(root, ".", func(name string, entry fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case entry.IsDir() && name == Scriptc:
			return fs.SkipDir
		case entry.IsDir() || !strings.HasSuffix(name, ".d.ts"):
			return nil
		}
		files[name], err = fs.ReadFile(root, name)
		return err
	})
	if err != nil {
		return nil, errors.Wrap(err, "read the library's declarations")
	}
	return files, nil
}
