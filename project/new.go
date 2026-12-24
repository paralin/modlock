package project

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/paralin/modlock/check"
	"github.com/paralin/modlock/js"
	"github.com/paralin/modlock/luau"
	"github.com/paralin/modlock/project/internal/starter"
	"github.com/paralin/modlock/python"
	"github.com/paralin/modlock/src/wasm"
	"github.com/pkg/errors"
)

// Module is the Go module of the Modlock library mods import.
const Module = "github.com/paralin/modlock"

// Extension is the identifier of the Modlock extension for VS Code and the
// editors built on it, in the Visual Studio Marketplace and Open VSX.
const Extension = "modlock.modlock"

// LanguageExtension returns the identifier of the editor extension that reads
// language's sources, or "" when VS Code reads them itself, as it does
// TypeScript and JavaScript.
func LanguageExtension(language wasm.Manifest_Language) string {
	switch language {
	case wasm.Manifest_LANGUAGE_PYTHON:
		return "ms-python.python"
	case wasm.Manifest_LANGUAGE_LUAU:
		return "johnnymorganz.luau-lsp"
	case wasm.Manifest_LANGUAGE_GO:
		return "golang.go"
	default:
		return ""
	}
}

// New writes a project for a mod named name in language to dir, which must
// not exist or be empty. A Go project fetches the Modlock library at
// version, such as "v0.2.0" or "latest"; a script, Luau or Python project
// receives this release's library. output receives the tools' messages.
func New(ctx context.Context, dir, name string, language wasm.Manifest_Language, version string, output io.Writer) (*Project, error) {
	// Name the mod after its directory.
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, errors.Wrap(err, "create the project")
	}
	if err := Vacant(dir); err != nil {
		return nil, err
	}
	slug := filepath.Base(dir)
	if name == "" {
		name = title(slug)
	}

	// A Go project fetches its library with Go, so find Go before writing
	// anything: a project left half made would block the next attempt.
	if language == wasm.Manifest_LANGUAGE_GO {
		if _, err := exec.LookPath("go"); err != nil {
			return nil, errors.New("a Go mod needs Go: install it from https://go.dev/dl/, open a new terminal and run this again")
		}
	}

	// Choose its first files, offering the Modlock extension and the
	// language's own.
	extensions := []string{Extension}
	if id := LanguageExtension(language); id != "" {
		extensions = append(extensions, id)
	}
	files, err := starter.Files(starter.Mod{Language: language, Slug: slug, Name: name, Extensions: extensions})
	if err != nil {
		return nil, err
	}

	// Write the manifest and sources.
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, errors.Wrap(err, "create the project")
	}
	manifest := &wasm.Manifest{Slug: slug, Name: name, Version: "0.1.0", Language: language}
	if err := WriteManifest(filepath.Join(dir, ManifestFile), manifest); err != nil {
		return nil, err
	}
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, errors.Wrap(err, "create the project")
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return nil, errors.Wrap(err, "create the project")
		}
	}

	// Install the library.
	created := &Project{Dir: dir, Manifest: manifest}
	if err := created.installLibrary(ctx, version, output); err != nil {
		return nil, err
	}
	return created, nil
}

// installLibrary installs the library a new project imports. A Go project
// fetches it at version; the others receive this release's.
func (p *Project) installLibrary(ctx context.Context, version string, output io.Writer) error {
	switch p.Manifest.GetLanguage() {
	case wasm.Manifest_LANGUAGE_LUAU:
		return installTree(p.Dir, luau.Library)
	case wasm.Manifest_LANGUAGE_PYTHON:
		return installTree(p.Dir, python.Library)
	case wasm.Manifest_LANGUAGE_TYPESCRIPT, wasm.Manifest_LANGUAGE_JAVASCRIPT:
		library, err := js.Library(ctx)
		if err != nil {
			return err
		}
		return installDeclarations(library, p.Dir)
	}

	// Let Go fetch it and record what it needs.
	for _, arguments := range [][]string{{"get", Module + "@" + version}, {"mod", "tidy"}} {
		cmd := exec.CommandContext(ctx, "go", arguments...)
		cmd.Dir = p.Dir
		cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm")
		cmd.Stdout = output
		cmd.Stderr = output
		if err := cmd.Run(); err != nil {
			return errors.Wrapf(err, "go %s", strings.Join(arguments, " "))
		}
	}
	return nil
}

// Vacant reports whether a project can be created in dir: its last element
// is a valid slug, and it does not exist or is empty. The error says what to
// change.
func Vacant(dir string) error {
	if err := check.Slug(filepath.Base(dir)); err != nil {
		return errors.Wrap(err, "name the directory as the mod's slug")
	}
	if entries, err := os.ReadDir(dir); err == nil && len(entries) > 0 {
		return errors.Errorf("%s already has files in it; choose another name", dir)
	}
	return nil
}

// SlugFor turns a display name into a slug, such as "Zombie Tag!" into
// "zombie-tag". It returns "" for a name with no ASCII letter or digit.
func SlugFor(name string) string {
	words := strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9')
	})
	return strings.Join(words, "-")
}

// title turns a slug into a display name, such as "my-mod" into "My Mod".
func title(slug string) string {
	words := strings.FieldsFunc(slug, func(r rune) bool { return r == '-' })
	for i, word := range words {
		words[i] = strings.ToUpper(word[:1]) + word[1:]
	}
	return strings.Join(words, " ")
}
