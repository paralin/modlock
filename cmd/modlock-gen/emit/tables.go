package emit

import (
	"cmp"
	"math"
	"strings"
	"text/template"

	"github.com/paralin/modlock/cmd/modlock-gen/lang"
	"github.com/paralin/modlock/cmd/modlock-gen/schema"
	"github.com/paralin/modlock/src/wasm/sdk"
	"github.com/pkg/errors"
)

// portraits is the directory of the heroes' small stock portraits, as an image's
// src names it.
const portraits = "file://{images}/heroes/"

// writeGoBits returns mod/bits.go: the names of the input and collision bits.
func writeGoBits(s *schema.Schema) ([]byte, error) {
	return renderGo("bits.go.tmpl", tableFuncs(s, lang.Camel), s)
}

// writeGoHeroes returns mod/heroes.gen.go: the released heroes.
func writeGoHeroes(s *schema.Schema) ([]byte, error) {
	return renderGo("heroes.go.tmpl", tableFuncs(s, lang.Camel), s)
}

// writeGoTheme returns mod/theme/theme.go: the HUD kit's tokens.
func writeGoTheme(s *schema.Schema) ([]byte, error) {
	return renderGo("theme.go.tmpl", tableFuncs(s, lang.Camel), s)
}

// writeTypeScriptBits returns js/src/bits.ts: the names of the input and collision
// bits.
func writeTypeScriptBits(s *schema.Schema) ([]byte, error) {
	return render("bits.ts.tmpl", tableFuncs(s, lang.LowerCamel), s)
}

// writeTypeScriptHeroes returns js/src/heroes.gen.ts: the released heroes.
func writeTypeScriptHeroes(s *schema.Schema) ([]byte, error) {
	return render("heroes.ts.tmpl", tableFuncs(s, lang.LowerCamel), s)
}

// writeTypeScriptTheme returns js/src/theme.ts: the HUD kit's tokens.
func writeTypeScriptTheme(s *schema.Schema) ([]byte, error) {
	return render("theme.ts.tmpl", tableFuncs(s, lang.LowerCamel), s)
}

// writeLuauTheme returns luau/modlock/theme.luau: the HUD kit's tokens.
func writeLuauTheme(s *schema.Schema) ([]byte, error) {
	return render("theme.luau.tmpl", tableFuncs(s, lang.LowerCamel), s)
}

// writePythonTheme returns python/modlock/theme.py: the HUD kit's tokens.
func writePythonTheme(s *schema.Schema) ([]byte, error) {
	return render("theme.py.tmpl", tableFuncs(s, keep), s)
}

// writePythonHeroes returns python/modlock/hero_table.py: the released heroes.
func writePythonHeroes(s *schema.Schema) ([]byte, error) {
	return render("hero_table.py.tmpl", tableFuncs(s, keep), s)
}

// tableFuncs returns the template functions of the files that hold tables, whose
// comments spell a call as spell does.
func tableFuncs(s *schema.Schema, spell func(string) string) template.FuncMap {
	return template.FuncMap{
		"table": func(name string) (*schema.Enum, error) {
			if e := s.Tables[name]; e != nil {
				return e, nil
			}
			return nil, errors.Errorf("the schema has no table %s", name)
		},
		"bits":     func() []*schema.Enum { return []*schema.Enum{s.Tables["Buttons"], s.Tables["Layers"]} },
		"form":     func(e *schema.Enum) string { return e.Table.GetForm().String() },
		"holds":    tokenKind,
		"reflow":   func(text string) string { return lang.Reflow(columns, text) },
		"inner":    func(text string) string { return lang.Reflow(columns-4, text) },
		"spelled":  func(text string) string { return s.Spell(text, spell) },
		"goentry":  goEntry,
		"number":   number,
		"whole":    func(value float64) bool { return value == math.Trunc(value) },
		"upper":    func(name string) string { return strings.ToUpper(lang.Snake(name)) },
		"portrait": func(v *schema.EnumValue) string { return portraits + v.Token.GetHero().GetPortrait() },
		"spell":    func() func(string) string { return lang.LowerCamel },
		"tsunion":  tsUnion,
	}
}

// tokenKind returns what the entries of e hold, such as text, as its first entry
// does.
func tokenKind(e *schema.Enum) (string, error) {
	switch e.Values[0].Token.GetValue().(type) {
	case *sdk.Token_Text:
		return "text", nil
	case *sdk.Token_Number:
		return "number", nil
	case *sdk.Token_Font:
		return "font", nil
	case *sdk.Token_Box:
		return "box", nil
	}
	return "", errors.Errorf("no library declares the values of %s", e.Name)
}

// goEntry returns the Go name of the entry v of e.
func goEntry(e *schema.Enum, v *schema.EnumValue) string {
	return e.Table.GetGoPrefix() + cmp.Or(v.Token.GetGoName(), lang.Camel(v.Short)) + e.Table.GetGoSuffix()
}

// tsUnion returns the names of e's entries as a TypeScript union, on one line when
// it fits.
func tsUnion(e *schema.Enum) string {
	// Name each entry.
	names := lang.Quote("'", e.Names(lang.LowerCamel))

	// Break before each name when one line is too long.
	line := " " + strings.Join(names, " | ")
	if len("export type "+e.Name+" =")+len(line) > 80 {
		return "\n  | " + strings.Join(names, "\n  | ")
	}
	return line
}
