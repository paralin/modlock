package entity

import "github.com/paralin/modlock/cmd/modlock-gen/lang"

// Class is one entity class.
type Class struct {
	// Name is the class name.
	Name string
	// Base is the class it derives from, or empty for the root.
	Base string
	// Fields are the class's own fields the host can read, in declaration order.
	Fields []*Field
	// Inputs are the inputs the class accepts and its bases do not.
	Inputs []*Input
}

// declared returns the classes after the root as l can declare them. A class
// skips a field or input whose type conflicts with an inherited one of the same
// name, and one skip rejects. The root's handle conflicts with every field.
func (g *Game) declared(l *lang.Language, skip func(string) bool) []*Class {
	visible := map[string]map[string]string{entityRoot: {"handle": ""}}
	classes := make([]*Class, 0, len(g.Classes))
	for _, c := range g.Classes[1:] {
		// Start from the types the class inherits.
		own := map[string]string{}
		for name, typ := range visible[c.Base] {
			own[name] = typ
		}
		visible[c.Name] = own
		agrees := func(name, typ string) bool {
			if inherited, ok := own[name]; ok && inherited != typ {
				return false
			}
			own[name] = typ
			return true
		}

		// Keep the members that agree with them.
		view := &Class{Name: c.Name, Base: c.Base}
		for _, f := range c.Fields {
			if !skip(f.Name) && agrees(f.Name, f.Type(l)) {
				view.Fields = append(view.Fields, f)
			}
		}
		for _, in := range c.Inputs {
			if agrees("input "+in.Name, in.Value) {
				view.Inputs = append(view.Inputs, in)
			}
		}
		classes = append(classes, view)
	}
	return classes
}
