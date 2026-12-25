package project

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paralin/modlock/src/wasm"
)

// TestNewLuau creates a Luau project, which carries its library, and opens it.
func TestNewLuau(t *testing.T) {
	// Name the mod after its directory.
	dir := filepath.Join(t.TempDir(), "zombie-tag")
	created, err := New(t.Context(), dir, "", wasm.Manifest_LANGUAGE_LUAU, "", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	opened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !opened.Manifest.EqualVT(created.Manifest) || opened.Manifest.GetName() != "Zombie Tag" || opened.Manifest.GetSlug() != "zombie-tag" {
		t.Errorf("opened %v, want the created %v named Zombie Tag", opened.Manifest, created.Manifest)
	}

	// It holds its entry, the library and the editor's extensions.
	for name, want := range map[string]string{
		"main.luau":                              `"Zombie Tag"`,
		LibraryDir + "/modlock/console.luau":     "",
		filepath.Join(".vscode/extensions.json"): Extension,
	} {
		if data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name))); err != nil || !strings.Contains(string(data), want) {
			t.Errorf("%s: %v, want %q in it", name, err, want)
		}
	}

	// A second project does not fit in the same directory.
	if _, err := New(t.Context(), dir, "", wasm.Manifest_LANGUAGE_LUAU, "", io.Discard); err == nil || !strings.Contains(err.Error(), "already has files") {
		t.Errorf("created over a project: %v", err)
	}
}

// TestNewRefuses refuses a directory whose name is no slug and a language it
// cannot write, and leaves nothing behind.
func TestNewRefuses(t *testing.T) {
	for name, language := range map[string]wasm.Manifest_Language{
		"Zombie Tag": wasm.Manifest_LANGUAGE_LUAU,
		"zombie-tag": wasm.Manifest_LANGUAGE_UNKNOWN,
	} {
		dir := filepath.Join(t.TempDir(), name)
		if created, err := New(t.Context(), dir, "", language, "", io.Discard); err == nil || created != nil {
			t.Errorf("%s in %s: got %v, %v; want a refusal", name, language, created, err)
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("%s in %s left %v", name, language, err)
		}
	}
}

// TestVacant checks that a project goes in a directory that is missing or
// empty and named by a slug.
func TestVacant(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, root, "taken/notes.txt", "notes")
	for name, want := range map[string]string{
		"missing": "", "empty": "", "taken": "already has files", "Not A Slug": "name the directory as the mod's slug",
	} {
		err := Vacant(filepath.Join(root, name))
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: got %v, want %q", name, err, want)
		}
	}
}

// TestNames turns display names into slugs and slugs into display names.
func TestNames(t *testing.T) {
	for name, want := range map[string]string{
		"Zombie Tag!": "zombie-tag", "  1v1 -- Duel ": "1v1-duel", "Café": "caf", "": "", "¡¿?!": "",
	} {
		if got := SlugFor(name); got != want {
			t.Errorf("SlugFor(%q) = %q, want %q", name, got, want)
		}
	}
	for slug, want := range map[string]string{"my-mod": "My Mod", "1v1": "1v1", "a--b-": "A B", "": ""} {
		if got := title(slug); got != want {
			t.Errorf("title(%q) = %q, want %q", slug, got, want)
		}
	}
}

// TestLanguageExtension names an editor extension for each language but the
// two VS Code reads itself.
func TestLanguageExtension(t *testing.T) {
	for language, want := range map[wasm.Manifest_Language]string{
		wasm.Manifest_LANGUAGE_GO:         "golang.go",
		wasm.Manifest_LANGUAGE_PYTHON:     "ms-python.python",
		wasm.Manifest_LANGUAGE_LUAU:       "johnnymorganz.luau-lsp",
		wasm.Manifest_LANGUAGE_TYPESCRIPT: "",
		wasm.Manifest_LANGUAGE_JAVASCRIPT: "",
	} {
		if got := LanguageExtension(language); got != want {
			t.Errorf("%s: %q, want %q", language, got, want)
		}
	}
}
