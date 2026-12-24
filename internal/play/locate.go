package play

import (
	"os"
	"path/filepath"

	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/symbols"
)

// locator names the sources of the mods' slow frames.
type locator struct {
	// dirs are the mods' build directories by slug, as the host names a mod.
	dirs map[string]string
}

// newLocator returns the locator of mods.
func newLocator(mods []mod) *locator {
	dirs := make(map[string]string, len(mods))
	for _, each := range mods {
		dirs[each.manifest.GetSlug()] = each.dir
	}
	return &locator{dirs: dirs}
}

// locate names the source file, line and symbol of each frame in a slow frame
// report, from the symbols beside the mod's build. It changes the event.
func (l *locator) locate(event *control.HostEvent) {
	// Find the mod's build.
	slow := event.GetSlowFrame()
	dir, ok := l.dirs[slow.GetMod()]
	if slow == nil || !ok {
		return
	}

	// Read its symbols now, because a reload replaces them. A missing file
	// names nothing.
	script, _ := os.ReadFile(filepath.Join(dir, project.SourceMapEntry))
	module, _ := os.ReadFile(filepath.Join(dir, project.WasmSymbolsEntry))
	symbols.Parse(script, module).Apply(slow.GetReport().GetSamples(), dir)
}
