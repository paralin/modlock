// Package symbols resolves minified JS and compiled WASM stack frames back to
// their source files, lines, and function names using build-time symbol
// sidecars (mod.js.map and mod.wasm.symbols.json).
package symbols

import (
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/paralin/modlock/internal/toolchain/sourcemap"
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
	// Keep each sidecar that decodes.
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

// applyFrame resolves one frame using t's JS or WASM symbols.
func (t *Table) applyFrame(frame *profile.StackFrame, baseDir string) {
	switch {
	case t.jsMap != nil && frame.GetFile() == "mod.js":
		// Move a bundle's frame to its source, keeping its function name
		// unless the map carries the original.
		at, ok := t.jsMap.Locate(int(frame.GetLine()), int(frame.GetColumn()))
		if !ok {
			return
		}
		file := filepath.FromSlash(at.Source)
		if baseDir != "" && !filepath.IsAbs(file) {
			file = filepath.Join(baseDir, file)
		}
		frame.File, frame.Line, frame.Column = file, uint32(at.Line), uint32(at.Column)
		if at.Name != "" {
			frame.Function = at.Name
		}
	case frame.GetFile() == "":
		// Name a WASM function by its index.
		if index, ok := parseWasmFuncIndex(frame.GetFunction()); ok && t.wasmNames[index] != "" {
			frame.Function = t.wasmNames[index]
		}
	}
}

// parseWasmFuncIndex extracts N from "<wasm function N>".
func parseWasmFuncIndex(function string) (uint32, bool) {
	// Take the digits between the prefix and the bracket.
	text, named := strings.CutPrefix(function, "<wasm function ")
	text, closed := strings.CutSuffix(text, ">")
	index, err := strconv.ParseUint(text, 10, 32)
	return uint32(index), named && closed && err == nil
}
