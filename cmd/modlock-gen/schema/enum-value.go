package schema

import "github.com/paralin/modlock/src/wasm/sdk"

// EnumValue is one value of an enum.
type EnumValue struct {
	// Name is the value's name in the schema, such as SCREEN_EFFECT_MATCH_INTRO.
	Name string
	// Short is its snake_case name without the enum's prefix, such as
	// match_intro.
	Short string
	// Number is its number.
	Number int32
	// Doc is its comment.
	Doc string
	// Token is a table's entry, or nil.
	Token *sdk.Token
	// Element is the element a kind of node draws, or nil.
	Element *sdk.Element
	// Shape is what a rule's names look like, or nil.
	Shape *sdk.Shape
	// Refusal is a list of refused names, or nil.
	Refusal *sdk.Refusal
}

// DocAs returns v's comment for a library that names the value name.
func (v *EnumValue) DocAs(name string) string {
	return Rename(v.Doc, v.Name, name)
}
