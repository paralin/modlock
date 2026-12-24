package entity

import (
	"slices"
	"strings"
	"text/template"

	"github.com/paralin/modlock/cmd/modlock-gen/lang"
)

// pythonFuncs returns the functions of the Python templates. No attribute takes
// a reserved word or a name with a leading underscore, which the library keeps
// for its own.
func pythonFuncs(g *Game) template.FuncMap {
	l := lang.Python
	return template.FuncMap{
		"classes": func() []*Class {
			return g.declared(l, func(name string) bool { return l.Reserved[name] || strings.HasPrefix(name, "_") })
		},
		"scalar": l.Scalar, "language": func() *lang.Language { return l },
		"variables": func(typ string) []string { return g.variableNames(l, typ) },
		"spelled": func(keys []Key) []Key {
			return slices.DeleteFunc(slices.Clone(keys), func(k Key) bool { return l.Reserved[k.Name] })
		},
	}
}
