package mod

import (
	"maps"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// layerSources are the libraries that name collision layers: where each one's
// list lies in its file, and how a line of the list gives a name and a bit.
var layerSources = map[string]struct{ list, line *regexp.Regexp }{
	"bits.go": {
		regexp.MustCompile(`(?s)(LayerSolid .*)`),
		regexp.MustCompile(`(?m)Layer(\w+) +uint64 += 1(?: << (\d+))?$`),
	},
	"../js/src/bits.ts": {
		regexp.MustCompile(`const Layers = \{([^}]*)\}`),
		regexp.MustCompile(`(?m)^  (\w+): 1n << (\d+)n,$`),
	},
	"../luau/modlock/init.luau": {
		regexp.MustCompile(`modlock\.Layers = \{([^}]*)\}`),
		regexp.MustCompile(`(?m)^\t(\w+) = (?:1|2 \^ (\d+)),$`),
	},
	"../python/modlock/__init__.py": {
		regexp.MustCompile(`(?s)class Layers\([^)]*\):(.*?)\n\n\n`),
		regexp.MustCompile(`(?m)^    ([A-Z_]+) = 1(?: << (\d+))?$`),
	},
}

// plainLayer drops what differs between the languages' spellings of a name.
func plainLayer(name string) string {
	return strings.ToLower(strings.ReplaceAll(name, "_", ""))
}

// list returns the part of the file at path that the group of re matches.
func list(t *testing.T, path string, re *regexp.Regexp) string {
	t.Helper()
	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	match := re.FindSubmatch(source)
	if match == nil {
		t.Fatalf("%s has no list of layers", path)
	}
	return string(match[1])
}

// TestLayersAgree compares the libraries' layers with the host's list of the
// game's layers, and with each other.
func TestLayersAgree(t *testing.T) {
	// Read the game's layers in the order of their bits.
	header := list(t, "../include/modlock/gameinterop/native_trace.h",
		regexp.MustCompile(`enum class TraceLayer[^{]*\{([^}]*)\}`))
	var game []string
	for _, match := range regexp.MustCompile(`\bk(\w+)`).FindAllStringSubmatch(header, -1) {
		game = append(game, plainLayer(match[1]))
	}

	// Read each library's layers and check each bit against the game's name.
	libraries := make(map[string]map[string]int, len(layerSources))
	for path, source := range layerSources {
		layers := make(map[string]int)
		for _, match := range source.line.FindAllStringSubmatch(list(t, path, source.list), -1) {
			// A first layer written as 1 has no shift.
			bit, _ := strconv.Atoi(match[2])
			name := plainLayer(match[1])
			layers[name] = bit
			if bit >= len(game) || game[bit] != name && game[bit] != "unit"+name {
				t.Errorf("%s: layer %s has bit %d, which is not the game's", path, name, bit)
			}
		}
		libraries[path] = layers
	}

	// Compare the other libraries with this one.
	want := libraries["bits.go"]
	if len(want) == 0 {
		t.Fatal("bits.go names no layers")
	}
	for path, layers := range libraries {
		if !maps.Equal(layers, want) {
			t.Errorf("%s names the layers %v, and bits.go names %v", path, layers, want)
		}
	}
}
