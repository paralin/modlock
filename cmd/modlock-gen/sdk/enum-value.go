package sdk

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
}
