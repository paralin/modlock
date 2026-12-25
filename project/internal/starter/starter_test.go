package starter

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/paralin/modlock/src/wasm"
)

// TestFiles checks each language's files, with a name that needs quoting
// written as that language reads it.
func TestFiles(t *testing.T) {
	for language, want := range map[wasm.Manifest_Language]struct {
		main  string
		names string
		files []string
	}{
		wasm.Manifest_LANGUAGE_GO:         {"main.go", `"Ada's \"Duel\""`, []string{"go.mod"}},
		wasm.Manifest_LANGUAGE_TYPESCRIPT: {"main.ts", `'Ada\'s "Duel"'`, []string{"tsconfig.json"}},
		wasm.Manifest_LANGUAGE_JAVASCRIPT: {"main.js", `'Ada\'s "Duel"'`, []string{"tsconfig.json"}},
		wasm.Manifest_LANGUAGE_LUAU:       {"main.luau", `"Ada's \"Duel\""`, []string{".luaurc"}},
		wasm.Manifest_LANGUAGE_PYTHON:     {"main.py", `"Ada's \"Duel\""`, []string{"pyrightconfig.json"}},
	} {
		// Each mod has its entry, its configuration and two files for tools.
		files, err := Files(Mod{Language: language, Slug: "net", Name: `Ada's "Duel"`, Extensions: []string{"a.b"}})
		if err != nil {
			t.Fatalf("%s: %v", language, err)
		}
		names := slices.Sorted(slices.Values(append(want.files, want.main, ".gitignore", ".vscode/extensions.json")))
		if got := slices.Sorted(maps.Keys(files)); !slices.Equal(got, names) {
			t.Errorf("%s: files %v, want %v", language, got, names)
		}

		// The entry names the mod, with no placeholder left in any file.
		if !strings.Contains(files[want.main], want.names) {
			t.Errorf("%s: %s does not name the mod as %s:\n%s", language, want.main, want.names, files[want.main])
		}
		for name, content := range files {
			if strings.Contains(content, "{{") || !strings.HasSuffix(content, "\n") {
				t.Errorf("%s: %s has a placeholder or no last newline:\n%s", language, name, content)
			}
		}

		// The editor offers the extensions.
		var offered struct{ Recommendations []string }
		if err := json.Unmarshal([]byte(files[".vscode/extensions.json"]), &offered); err != nil || !slices.Equal(offered.Recommendations, []string{"a.b"}) {
			t.Errorf("%s: extensions %v, %v; want a.b", language, offered.Recommendations, err)
		}
	}
}

// TestFilesModule checks that a Go mod's module path cannot be a standard
// package's, whatever the mod's slug.
func TestFilesModule(t *testing.T) {
	files, err := Files(Mod{Language: wasm.Manifest_LANGUAGE_GO, Slug: "net", Name: "Net"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(files["go.mod"], "module mods/net\n") || !strings.HasPrefix(files["main.go"], "// Command net is") {
		t.Errorf("go.mod:\n%s\nmain.go:\n%s", files["go.mod"], files["main.go"])
	}
}

// TestFilesRefusesLanguage refuses a language with no starter.
func TestFilesRefusesLanguage(t *testing.T) {
	if files, err := Files(Mod{Slug: "duel", Name: "Duel"}); err == nil || files != nil {
		t.Errorf("got %v, %v; want a refusal", files, err)
	}
}

// TestScriptConfig checks that both script languages get valid JSON, and that
// only a JavaScript mod has its JavaScript checked.
func TestScriptConfig(t *testing.T) {
	for language, checked := range map[wasm.Manifest_Language]bool{
		wasm.Manifest_LANGUAGE_TYPESCRIPT: false,
		wasm.Manifest_LANGUAGE_JAVASCRIPT: true,
	} {
		var config struct {
			CompilerOptions struct{ AllowJs, CheckJs, Strict bool }
		}
		if err := json.Unmarshal([]byte(ScriptConfig(language)), &config); err != nil {
			t.Fatalf("%s: %v", language, err)
		}
		if options := config.CompilerOptions; options.AllowJs != checked || options.CheckJs != checked || !options.Strict {
			t.Errorf("%s: %+v, want JavaScript checked: %v", language, options, checked)
		}
	}
}

// TestRefreshPythonConfig checks that a configuration an earlier version wrote
// is replaced, with either line ending, and that an edited or missing one is
// left alone.
func TestRefreshPythonConfig(t *testing.T) {
	for name, test := range map[string]struct{ before, after string }{
		"first":        {pythonConfigsBefore[0], pythonConfig},
		"second":       {pythonConfigsBefore[1], pythonConfig},
		"windows":      {strings.ReplaceAll(pythonConfigsBefore[0], "\n", "\r\n"), pythonConfig},
		"current":      {pythonConfig, pythonConfig},
		"edited":       {pythonConfigsBefore[0] + "\n", pythonConfigsBefore[0] + "\n"},
		"empty object": {"{}", "{}"},
	} {
		dir := t.TempDir()
		file := filepath.Join(dir, "pyrightconfig.json")
		if err := os.WriteFile(file, []byte(test.before), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := RefreshPythonConfig(dir); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got, err := os.ReadFile(file); err != nil || string(got) != test.after {
			t.Errorf("%s: got %v\n%s\nwant\n%s", name, err, got, test.after)
		}
	}

	// A project without one keeps none.
	dir := t.TempDir()
	if err := RefreshPythonConfig(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "pyrightconfig.json")); !os.IsNotExist(err) {
		t.Errorf("a missing configuration: got %v, want none written", err)
	}
}
