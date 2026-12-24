package schema

import (
	"slices"

	"github.com/paralin/modlock/src/wasm/sdk"
)

// Element is an element a mod draws.
type Element struct {
	// Name is its name in the schema, such as menuClose.
	Name string
	// Doc is its comment, which starts with Name.
	Doc string
	// Kind is the Kind value its node carries.
	Kind *EnumValue
	// Input is the case of the node's input it fills, or nil.
	Input *Field
	// Group is the node's message field that holds its own properties, such as
	// menu, or nil. An input's is Input.
	Group *Field
	// Children says what it holds.
	Children sdk.Element_Children
	// Shared are the properties every element takes, in schema order.
	Shared []*Property
	// Own are its other properties in schema order.
	Own []*Property
	// Handlers are the events it tells the mod of.
	Handlers []*Handler
}

// Properties returns the shared properties and e's own.
func (e *Element) Properties() []*Property {
	return slices.Concat(e.Shared, e.Own)
}

// Takes reports whether e has a property called name.
func (e *Element) Takes(name string) bool {
	return slices.ContainsFunc(e.Properties(), func(p *Property) bool { return p.Name == name })
}
