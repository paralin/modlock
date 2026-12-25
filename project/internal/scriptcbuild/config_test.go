package scriptcbuild

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/paralin/modlock/js"
)

// TestProjectPaths checks which of a project's path mappings the build keeps:
// its own, aimed at the mirror, and the library's only when the project maps
// the library to TypeScript source.
func TestProjectPaths(t *testing.T) {
	mirror := t.TempDir()
	for name, test := range map[string]struct {
		paths map[string][]string
		want  map[string][]string
	}{
		"none": {nil, map[string][]string{}},
		"own": {
			map[string][]string{"kit/*": {"./src/kit/*", "./more/*"}, "@aptre/protobuf-es-lite/message": {"./m.ts"}},
			map[string][]string{"kit/*": {"src/kit/*", "more/*"}},
		},
		"installed library": {
			map[string][]string{"modlock": {"./node_modules/modlock/index.d.ts"}, "modlock/console": {"./console.ts"}},
			map[string][]string{},
		},
		"library source": {
			map[string][]string{"modlock": {"./src/index.ts"}, "modlock/console": {"./src/console.ts"}},
			map[string][]string{"modlock": {"src/index.ts"}, "modlock/console": {"src/console.ts"}},
		},
	} {
		// Show the paths as the type checker does.
		shown, err := json.Marshal(map[string]any{"compilerOptions": map[string]any{"paths": test.paths}})
		if err != nil {
			t.Fatal(err)
		}
		own, err := Source{Dir: t.TempDir(), Tsgo: fakeTsgo(t, string(shown), "0")}.projectPaths(t.Context(), mirror)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		// Each kept mapping names files in the mirror.
		if len(own) != len(test.want) {
			t.Errorf("%s: kept %v, want %v", name, own, test.want)
		}
		for module, targets := range test.want {
			for i, target := range targets {
				targets[i] = filepath.Join(mirror, filepath.FromSlash(target))
			}
			if !slices.Equal(own[module], targets) {
				t.Errorf("%s: %s maps to %v, want %v", name, module, own[module], targets)
			}
		}
	}
}

// TestProjectPathsFails checks that a type checker that fails or shows no
// configuration ends the build.
func TestProjectPathsFails(t *testing.T) {
	for name, tsgo := range map[string]string{
		"failed":   fakeTsgo(t, "{}", "1"),
		"not JSON": fakeTsgo(t, "error TS5083", "0"),
	} {
		own, err := Source{Dir: t.TempDir(), Tsgo: tsgo}.projectPaths(t.Context(), t.TempDir())
		if err == nil || !strings.Contains(err.Error(), "read the project's configuration") {
			t.Errorf("%s: got %v, %v; want a failure", name, own, err)
		}
	}
}

// TestWriteEntry checks the files the compiler reads: an entry that loads the
// mod's main module, a profile, and a configuration that extends the
// project's and maps the library once.
func TestWriteEntry(t *testing.T) {
	// The project maps the library to its own source, and has a tsconfig.json.
	project, library := t.TempDir(), t.TempDir()
	writeTree(t, project, map[string]string{"tsconfig.json": "{}"})
	dir := filepath.Join(t.TempDir(), entryDir)
	own := map[string][]string{"modlock": {"own.ts"}, "kit": {"kit.ts"}}
	if err := (Source{Dir: project, Entry: "src/main.ts", Library: library}).writeEntry(dir, own); err != nil {
		t.Fatal(err)
	}

	// The entry loads the mod, and the profile exists.
	entry, err := os.ReadFile(filepath.Join(dir, "entry.ts"))
	if err != nil || !strings.Contains(string(entry), "import '../src/main.ts'") {
		t.Errorf("the entry does not load the mod: %v\n%s", err, entry)
	}
	if !isFile(filepath.Join(dir, "profile.json")) {
		t.Error("no profile was written")
	}

	// The configuration holds one library, the project's.
	data, err := os.ReadFile(filepath.Join(dir, "tsconfig.json"))
	if err != nil {
		t.Fatal(err)
	}
	var config tsConfig
	if err := json.Unmarshal(data, &config); err != nil {
		t.Fatal(err)
	}
	if want := filepath.ToSlash(filepath.Join(project, "tsconfig.json")); config.Extends != want {
		t.Errorf("extends %q, want %q", config.Extends, want)
	}
	paths := config.CompilerOptions.Paths
	if !slices.Equal(paths["modlock"], own["modlock"]) || !slices.Equal(paths["kit"], own["kit"]) || paths["modlock/console"] != nil {
		t.Errorf("paths %v, want the project's library alone", paths)
	}
	runtime := filepath.Join(library, js.Scriptc, js.ScriptcProtobuf, "index.ts")
	if !slices.Equal(paths["@aptre/protobuf-es-lite"], []string{runtime}) {
		t.Errorf("the protobuf runtime maps to %v, want %s", paths["@aptre/protobuf-es-lite"], runtime)
	}
}
