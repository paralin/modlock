package emit

import (
	"maps"

	"github.com/paralin/modlock/cmd/modlock-gen/schema"
	"github.com/paralin/modlock/src/wasm/sdk"
)

// writeNames returns the writer of the rules side checks in TypeScript:
// panorama/src/gen/names.ts for the renderer and js/src/rules.gen.ts for the mod
// library.
func writeNames(side sdk.Side) func(*schema.Schema) ([]byte, error) {
	return func(s *schema.Schema) ([]byte, error) {
		return render("names.ts.tmpl", ruleFuncs(s, side, columns), s)
	}
}

// writeReports returns panorama/src/gen/reports.ts: the writers of the commands
// the renderer reports with.
func writeReports(s *schema.Schema) ([]byte, error) {
	funcs := ruleFuncs(s, sdk.Side_RENDERER, columns)
	maps.Copy(funcs, reportFuncs(s))
	return render("reports.ts.tmpl", funcs, s)
}
