// Package symbols resolves minified JS and compiled WASM stack frames back to
// their source files, lines, and function names using build-time symbol
// sidecars (mod.js.map and mod.wasm.symbols.json).
package symbols

import (
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/paralin/modlock/internal/sourcemap"
	"github.com/paralin/modlock/src/wasm/profile"
)

// SidecarNames lists the private symbol sidecar filenames a mod build may emit.
var SidecarNames = []string{"mod.js.map", "mod.wasm.symbols.json"}

// Table holds parsed symbol sidecars for one mod release.
type Table struct {
	// jsMap is the parsed version 3 source map for QuickJS bundles, if any.
	jsMap *sourcemap.Map
	// wasmNames maps WASM function indices to debug names, if any.
	wasmNames map[uint32]string
}

// Parse builds a Table from optional raw mod.js.map and mod.wasm.symbols.json
// bytes. Malformed or nil inputs are ignored so symbolication degrades
// gracefully to raw frames.
func Parse(jsMapJSON, wasmSymbolsJSON []byte) *Table {
	t := &Table{}
	if len(jsMapJSON) > 0 {
		t.jsMap, _ = sourcemap.Parse(jsMapJSON)
	}
	if len(wasmSymbolsJSON) > 0 {
		var names map[uint32]string
		if json.Unmarshal(wasmSymbolsJSON, &names) == nil {
			t.wasmNames = names
		}
	}
	return t
}

// Empty reports whether t carries neither JS nor WASM symbols.
func (t *Table) Empty() bool {
	return t == nil || (t.jsMap == nil && len(t.wasmNames) == 0)
}

// Apply rewrites frames in samples in place using t. When baseDir is non-empty,
// relative JS source paths are joined onto baseDir.
func (t *Table) Apply(samples *profile.StackSamples, baseDir string) {
	if t.Empty() || samples == nil {
		return
	}
	for _, stack := range samples.GetStacks() {
		for _, frame := range stack.GetFrames() {
			t.applyFrame(frame, baseDir)
		}
	}
}

// applyFrame resolves one StackFrame using t's JS or WASM map.
func (t *Table) applyFrame(frame *profile.StackFrame, baseDir string) {
	if t.jsMap != nil && frame.GetFile() == "mod.js" {
		if at, ok := t.jsMap.Locate(int(frame.GetLine()), int(frame.GetColumn())); ok {
			file := filepath.FromSlash(at.Source)
			if baseDir != "" && !filepath.IsAbs(file) {
				file = filepath.Join(baseDir, file)
			}
			frame.File = file
			frame.Line = uint32(at.Line)
			frame.Column = uint32(at.Column)
			if at.Name != "" {
				frame.Function = at.Name
			}
		}
		return
	}
	if len(t.wasmNames) > 0 && frame.GetFile() == "" {
		if idx, ok := parseWasmFuncIndex(frame.GetFunction()); ok {
			if name, exists := t.wasmNames[idx]; exists && name != "" {
				frame.Function = name
			}
		}
	}
}

// parseWasmFuncIndex extracts N from "<wasm function N>".
func parseWasmFuncIndex(fn string) (uint32, bool) {
	// Cut the text around the number.
	trimmed, ok := strings.CutPrefix(fn, "<wasm function ")
	if !ok {
		return 0, false
	}
	trimmed, ok = strings.CutSuffix(trimmed, ">")
	if !ok {
		return 0, false
	}

	// Read the number.
	n, err := strconv.ParseUint(trimmed, 10, 32)
	return uint32(n), err == nil
}
