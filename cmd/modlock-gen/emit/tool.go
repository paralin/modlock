package emit

import (
	"go/format"
	"maps"

	"github.com/paralin/modlock/cmd/modlock-gen/schema"
	"github.com/paralin/modlock/src/wasm/sdk"
	"github.com/pkg/errors"
)

// columns is the width of a comment, without its marker, in every language but
// C++.
const columns = 77

// writeGoRules returns internal/rules/rules.gen.go: what the command line's
// checks and sandbox hold a mod to.
func writeGoRules(s *schema.Schema) ([]byte, error) {
	funcs := ruleFuncs(s, sdk.Side_TOOL, columns)
	maps.Copy(funcs, reportFuncs(s))
	return renderGo("rules.go.tmpl", funcs, s)
}

// renderGo executes one of templates on data and lays it out as gofmt does.
func renderGo(name string, funcs map[string]any, data any) ([]byte, error) {
	source, err := render(name, funcs, data)
	if err != nil {
		return nil, err
	}
	formatted, err := format.Source(source)
	return formatted, errors.Wrap(err, "format")
}
