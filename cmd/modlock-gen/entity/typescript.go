package entity

import (
	"fmt"
	"text/template"

	"github.com/paralin/modlock/cmd/modlock-gen/lang"
)

// setter is the body of one TypeScript setter.
type setter struct {
	// Field is the field it writes.
	Field *Field
	// Statement writes value to the field.
	Statement string
}

// typeScriptFuncs returns the functions of the TypeScript templates. A class
// declares a getter and setter per field and a method per input, each a call to
// the host that names the class and the field or input, so a compiler that
// resolves members statically compiles them.
func typeScriptFuncs(g *Game) template.FuncMap {
	l := lang.TypeScript
	return template.FuncMap{
		"classes": func() []*Class { return g.declared(l, func(string) bool { return false }) },
		"scalar":  l.Scalar, "doc": typeScriptDoc, "result": typeScriptResult, "get": typeScriptGet, "set": typeScriptSet,
	}
}

// typeScriptResult returns the type of the getter and setter of f, whose value
// is undefined when the host cannot read it, unless f is a list.
func typeScriptResult(f *Field) string {
	if f.List {
		return f.Type(lang.TypeScript)
	}
	return f.Type(lang.TypeScript) + lang.TypeScript.Nullable
}

// typeScriptGet returns the statements that read f of c.
func typeScriptGet(c *Class, f *Field) string {
	names := fmt.Sprintf("'%s', '%s'", c.Name, f.Name)
	switch {
	case f.List:
		return fmt.Sprintf("return readFieldList(this.handle, %s, '%s') as %s", names, f.Wire, typeScriptResult(f))
	case f.Angles:
		return fmt.Sprintf("return readAngles(this, %s)", names)
	case f.Target != "":
		return fmt.Sprintf("const target = readHandle(this, %s)\n    return target === undefined ? undefined : new %s(target)", names, f.Target)
	}
	return fmt.Sprintf("return readField(this.handle, %s, '%s') as %s", names, f.Wire, typeScriptResult(f))
}

// typeScriptSet returns the setter of f of c, or nil for a string, since the
// host cannot write text.
func typeScriptSet(c *Class, f *Field) *setter {
	names := fmt.Sprintf("'%s', '%s'", c.Name, f.Name)
	switch {
	case f.List:
		return &setter{f, fmt.Sprintf("writeFieldList(this.handle, %s, '%s', value)", names, f.Wire)}
	case f.Angles:
		return &setter{f, fmt.Sprintf("putAngles(this, %s, value)", names)}
	case f.Target != "":
		return &setter{f, fmt.Sprintf("putHandle(this, %s, value)", names)}
	case f.Wire == "string":
		return nil
	}
	return &setter{f, fmt.Sprintf("put(this, %s, '%s', value)", names, f.Wire)}
}

// typeScriptDoc returns doc as the comment of a member, wrapped when long.
func typeScriptDoc(doc string) string {
	switch {
	case doc == "":
		return ""
	case len(doc) <= 70:
		return "  /** " + doc + " */\n"
	}
	return "  /**\n" + lang.Wrap("   * ", doc) + "   */\n"
}
