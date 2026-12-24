package sandbox

import (
	"path/filepath"
	"runtime/debug"
	"testing"
)

// TestEngineDirNamesTheLinkedWazero keeps a program that links a wazero fork
// from sharing compiled modules with one that links the original at the same
// required version.
func TestEngineDirNamesTheLinkedWazero(t *testing.T) {
	for name, test := range map[string]struct {
		// replace is the module that replaces wazero, or nil for none.
		replace *debug.Module
		// want is the directory's slash path.
		want string
	}{
		"original":        {nil, "github.com/tetratelabs/wazero@v1.12.1"},
		"fork":            {&debug.Module{Path: "example.com/fork/wazero", Version: "v0.0.1"}, "example.com/fork/wazero@v0.0.1"},
		"local directory": {&debug.Module{Path: "../wazero"}, ""},
	} {
		info := &debug.BuildInfo{Deps: []*debug.Module{
			{Path: "example.com/other", Version: "v1.0.0"},
			{Path: wazeroPath, Version: "v1.12.1", Replace: test.replace},
		}}
		if got := engineDir(info); got != filepath.FromSlash(test.want) {
			t.Errorf("%s: got %q, want %q", name, got, test.want)
		}
	}
}
