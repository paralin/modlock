package entity

import (
	"fmt"
	"slices"
	"strings"
	"text/template"

	"github.com/paralin/modlock/cmd/modlock-gen/lang"
)

// luauUnionLength is the most members one union type holds; the analyzer refuses
// a longer type.
const luauUnionLength = 400

// luauFuncs returns the functions of the Luau templates.
func luauFuncs(g *Game) template.FuncMap {
	l := lang.Luau
	return template.FuncMap{
		"classes": func() []*Class { return g.declared(l, func(string) bool { return false }) },
		"scalar":  l.Scalar, "language": func() *lang.Language { return l },
		"variables":  func(typ string) []string { return g.variableNames(l, typ) },
		"classNames": func() []string { return names(g.Classes, func(c *Class) string { return c.Name }) },
		"commands":   func() []string { return names(g.Commands, func(c *Variable) string { return c.Name }) },
		"unionType":  luauUnion,
	}
}

// luauUnion returns the exported type name, a union of the string singleton
// types of members, joined from unions of at most luauUnionLength members.
func luauUnion(name string, members []string) string {
	var b strings.Builder
	var parts []string
	for chunk := range slices.Chunk(members, luauUnionLength) {
		part := fmt.Sprintf("%s%d", name, len(parts))
		parts = append(parts, part)
		fmt.Fprintf(&b, "\ntype %s =\n", part)
		for _, member := range chunk {
			fmt.Fprintf(&b, "\t| %q\n", member)
		}
	}
	return b.String() + fmt.Sprintf("\nexport type %s = %s\n", name, strings.Join(parts, " | "))
}

// names returns the name name gives each of items.
func names[T any](items []T, name func(T) string) []string {
	list := make([]string, len(items))
	for i, item := range items {
		list[i] = name(item)
	}
	return list
}
