package sandbox

import (
	"path/filepath"
	"runtime/debug"

	"github.com/tetratelabs/wazero"
)

// wazeroPath is the module path this package imports wazero by.
const wazeroPath = "github.com/tetratelabs/wazero"

// CompilationCache returns a cache that keeps compiled modules in dir, or in
// memory when dir is empty or cannot hold them; a missing cache only costs
// compile time. Programs built with different wazero modules may share dir:
// each keeps its machine code in a directory of its own.
func CompilationCache(dir string) wazero.CompilationCache {
	// Use memory alone without a directory or a record of what is linked.
	info, ok := debug.ReadBuildInfo()
	if dir == "" || !ok {
		return wazero.NewCompilationCache()
	}

	// Keep the modules on disk when the linked wazero has a name.
	if engine := engineDir(info); engine != "" {
		if cache, err := wazero.NewCompilationCacheWithDir(filepath.Join(dir, engine)); err == nil {
			return cache
		}
	}
	return wazero.NewCompilationCache()
}

// engineDir names the wazero module the program in info links, as path@version.
// wazero keys its cache by the version go.mod requires, even when a replace
// directive links a fork, whose machine code crashes a program that links the
// original. It returns an empty string for a wazero replaced by a local
// directory, whose code can change under one name.
func engineDir(info *debug.BuildInfo) string {
	for _, dep := range info.Deps {
		if dep.Path != wazeroPath {
			continue
		}

		// Name the module that replaces it, if one does.
		if dep.Replace != nil {
			dep = dep.Replace
		}
		if dep.Version == "" {
			return ""
		}
		return filepath.FromSlash(dep.Path) + "@" + dep.Version
	}
	return ""
}
