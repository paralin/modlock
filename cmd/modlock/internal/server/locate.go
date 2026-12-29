package server

import (
	"os"
	"path/filepath"

	"github.com/paralin/modlock/moddata/symbols"
	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm/profile"
)

// locateFrames returns a handler that passes each host event to events, first
// naming the source file, line, and symbol of each frame in a slow frame
// report through the symbol sidecar beside the bundle in that mod's build
// directory among mods.
func locateFrames(mods []string, events func(*control.HostEvent)) func(*control.HostEvent) {
	// The host names each mod by its manifest's slug.
	dirs := make(map[string]string, len(mods))
	for _, dir := range mods {
		if manifest, err := project.ReadManifest(dir); err == nil {
			dirs[manifest.GetSlug()] = dir
		}
	}
	return func(event *control.HostEvent) {
		if slow := event.GetSlowFrame(); slow != nil {
			if dir, ok := dirs[slow.GetMod()]; ok {
				locateSamples(dir, slow.GetReport().GetSamples())
			}
		}
		events(event)
	}
}

// locateSamples rewrites the script and wasm frames of samples using the
// source map or wasm symbol sidecar in dir.
func locateSamples(dir string, samples *profile.StackSamples) {
	jsMap, _ := os.ReadFile(filepath.Join(dir, project.SourceMapEntry))
	wasmSyms, _ := os.ReadFile(filepath.Join(dir, project.WasmSymbolsEntry))
	symbols.Parse(jsMap, wasmSyms).Apply(samples, dir)
}
