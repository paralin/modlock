package emit

import (
	"cmp"
	"strings"
	"text/template"

	"github.com/paralin/modlock/cmd/modlock-gen/lang"
	"github.com/paralin/modlock/cmd/modlock-gen/schema"
	"github.com/pkg/errors"
)

// script types the schema in one script language.
type script struct {
	*lang.Language
}

// result is what a call returns in a script library.
type result struct {
	// Type is the declared type.
	Type string
	// Failure is the value a failed call returns.
	Failure string
}

// base returns the type of one value of f.
func (s script) base(f *schema.Field) string {
	switch {
	case f.Class != nil:
		return f.Class.Name
	case f.Message != nil:
		return cmp.Or(f.Message.Mapped(), f.Message.Name)
	case f.Enum != nil:
		return f.Enum.Name
	}
	return s.Scalar(f.ScalarKind())
}

// typ returns the type of f, repeated or not.
func (s script) typ(f *schema.Field) string {
	if f.Repeated {
		return s.ListOf(s.base(f))
	}
	return s.base(f)
}

// union returns the union of the types of o's cases. An encoder finds the case
// of a value by its type and takes the first that matches, so a later case of
// the same type, such as a Luau int64 after a double, only decodes.
func (s script) union(o *schema.Oneof) string {
	seen := map[string]bool{}
	var types []string
	for _, f := range o.Fields {
		if t := s.base(f); !seen[t] {
			seen[t] = true
			types = append(types, t)
		}
	}
	return strings.Join(types, " | ")
}

// result returns what c returns.
func (s script) result(c *schema.Call) result {
	switch f := c.Result; {
	case f == nil, f.Kind == "bool" && !f.Repeated && !f.Optional:
		return result{s.Bool, s.False}
	case f.Repeated:
		return result{s.typ(f), s.Empty}
	default:
		return result{s.base(f) + s.Nullable, s.Nil}
	}
}

// funcs returns the template functions the script writers share, with extra.
func (s script) funcs(extra template.FuncMap) template.FuncMap {
	funcs := template.FuncMap{
		"base": s.base, "union": s.union, "result": s.result, "name": s.Name, "key": s.Key,
		"spelling": func() func(string) string { return lang.LowerCamel },
	}
	for name, f := range extra {
		funcs[name] = f
	}
	return funcs
}

// codecKind returns the name the script codecs give f's protobuf type.
func codecKind(f *schema.Field) (string, error) {
	if f.Kind == "group" || strings.HasPrefix(f.Kind, "s") && f.Kind != "string" {
		return "", errors.Errorf("the script codecs have no %s for %s", f.Kind, f.Name)
	}
	return f.Kind, nil
}
