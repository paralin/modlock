package schema

// Form is how the mod libraries write a property's value.
type Form string

// The forms. Each library has one function for each that is not a plain copy, so
// a new property of any of these needs no code of its own.
const (
	// Plain is the value as the field's type holds it.
	Plain Form = "plain"
	// Number is a number, or text that reads as one.
	Number Form = "number"
	// Written is text, or a number as text.
	Written Form = "written"
	// Flag is a boolean whose false is the same as unset.
	Flag Form = "flag"
	// Ordinal is a whole number from zero.
	Ordinal Form = "ordinal"
	// Named is one of a choice's names.
	Named Form = "named"
	// Length is a size or, for an offset, a place.
	Length Form = "length"
	// Offset is a length in pixels or a percent alone.
	Offset Form = "offset"
	// Edges are distances from each side.
	Edges Form = "edges"
	// Color is a color in hex digits.
	Color Form = "color"
	// Styled is a style.
	Styled Form = "style"
	// Nested is another record.
	Nested Form = "nested"
	// Listed is a list of records.
	Listed Form = "listed"
	// Texts is a list of texts.
	Texts Form = "texts"
	// Classes are class names separated by spaces.
	Classes Form = "classes"
	// Variables are named values.
	Variables Form = "variables"
	// Item is an item's class name.
	Item Form = "item"
	// Tip is an ability and the player whose hero it reads.
	Tip Form = "tip"
	// JSON is any value JSON holds.
	JSON Form = "json"
	// Speaker is a player whose voice shows the element.
	Speaker Form = "speaker"
	// Steam is a player's Steam id.
	Steam Form = "steam"
	// Hero is a hero's id.
	Hero Form = "hero"
	// Index is a place in a list, from 0.
	Index Form = "index"
	// Pair is two numbers.
	Pair Form = "pair"
	// Factor is one number for both ways, or a pair.
	Factor Form = "factor"
	// Quad is four numbers.
	Quad Form = "quad"
	// Motion is a transition, or its seconds.
	Motion Form = "motion"
	// Blend is a gradient.
	Blend Form = "blend"
	// Cut is a clip.
	Cut Form = "cut"
	// Moved is a transform, which a style writes as properties of its own.
	Moved Form = "moved"
	// Template is the element each row of a list draws.
	Template Form = "template"
	// Rows are a list's rows.
	Rows Form = "rows"
	// Bound are a layout's bindings by their panels.
	Bound Form = "bound"
	// Heard is true while the mod listens to the handler Or names.
	Heard Form = "heard"
)

// face says how the libraries show a field whose type alone does not.
type face struct {
	// name is the property's name, or empty for the field's.
	name string
	// form is how a mod writes the value, or empty for what the type says.
	form Form
	// doc replaces the field's comment, where a mod writes something else.
	doc string
	// or names the property that stands in while this one is unset.
	or string
	// axis names an alignment's first and last places.
	axis string
	// required marks a property a mod must set.
	required bool
	// hidden marks a field the encoder fills without a property.
	hidden bool
	// beside are properties the field's encoding reads.
	beside []*Property
}

// choiceFace says how the libraries name an enum's values.
type choiceFace struct {
	// prefix is dropped from the start of each name.
	prefix string
	// named marks an enum the libraries declare as a type.
	named bool
}

// choiceFaces holds the enums that need more than their schema names.
var choiceFaces = map[string]choiceFace{
	"Easing":   {prefix: "ease_"},
	"HeroLook": {named: true},
	"HudPart":  {named: true},
	"Overflow": {named: true},
	"Scaling":  {named: true},
}

// The places an alignment names, across, down and in a label.
const (
	across = "left right"
	down   = "top bottom"
)

// faces holds each field a mod writes in another way than the field's name and
// type say, by its message and name. Every other field needs no entry.
var faces = map[string]face{
	// Every element.
	"Node.classes": {name: "class", doc: "Class names the element's classes in the mod's sheets, separated by spaces."},
	"Node.item": {form: Item, doc: "Item names an item by class name, such as \"upgrade_ability_power_shard\", whose\n" +
		"shop card shows in place of the tooltip while the pointer is over the element."},
	"Node.ability": {form: Tip, doc: "Ability names an ability whose window shows in place of the tooltip and the\n" +
		"shop card while the pointer is over the element."},
	"Node.ability_player": {hidden: true},
	"Node.hide_in_chat":   {form: Flag},
	"Node.speaking": {form: Speaker, doc: "Speaking shows the element only while the player hears this player on voice\n" +
		"chat, and for a moment after. The player's game shows and hides it, so\n" +
		"voices starting and stopping draw nothing again."},

	// The elements' own fields on the node.
	"Node.image":         {name: "src", required: true},
	"Node.layout":        {name: "src", required: true},
	"Node.data":          {form: JSON, doc: "Data is the JSON value the layout's own script reads with Modlock.data."},
	"Node.hero":          {form: Hero, required: true},
	"Node.hero_look":     {name: "look"},
	"Node.steam_id":      {form: Steam, required: true},
	"Node.document_text": {name: "text", required: true},
	"Node.focus_order":   {form: Ordinal},
	"Node.initial_focus": {form: Flag},
	"Node.submits":       {form: Flag},
	"Node.bindings":      {form: Bound},

	// The inputs, the list and the document.
	"TextEntry.text":        {name: "value", form: Written, doc: "Value is the text the box holds."},
	"Slider.value":          {form: Number},
	"Slider.wheel":          {form: Heard, or: "wheel", hidden: true},
	"Dropdown.options":      {required: true},
	"Dropdown.selected":     {form: Index},
	"Range.handles":         {required: true},
	"RangeHandle.name":      {required: true},
	"RangeHandle.value":     {form: Number, required: true},
	"DocumentInput.control": {hidden: true},
	"List.row": {form: Template, required: true, doc: "Row is the template each row is drawn from: a panel, label or image holding\n" +
		"at most fifteen more, with no buttons or inputs."},
	"List.row_height": {required: true},
	"List.rows":       {form: Rows, required: true, doc: "Rows are the list's rows."},
	"List.first":      {hidden: true},
	"List.total":      {hidden: true},
	"List.focus":      {hidden: true},
	"List.focus_at":   {hidden: true},

	// A layout's bindings and a timeline's steps.
	"Binding.panel":        {hidden: true},
	"Binding.press":        {form: Heard, or: "press", hidden: true},
	"Binding.classes":      {name: "class", doc: "Class adds classes from the layout's sheets, separated by spaces."},
	"Binding.image":        {name: "src"},
	"TimelineStep.at":      {required: true},
	"TimelineStep.classes": {name: "class", doc: "Class adds classes from the mod's sheets, separated by spaces."},

	// Records.
	"Cycle.style":        {required: true},
	"Cycle.seconds":      {required: true},
	"Clock.seconds":      {required: true},
	"Shadow.color":       {required: true},
	"Transition.seconds": {required: true},
	"Transition.curve": {form: Quad, doc: "Curve shapes the change in place of easing as a cubic Bezier curve's two\n" +
		"control points, [x1, y1, x2, y2], as CSS's cubic-bezier: each x is a share\n" +
		"of the time from 0 to 1, and a y outside 0 to 1 overshoots, such as\n" +
		"[0.75, 1.5, 0.95, 1.4] for a pop that springs past its end."},

	// A style.
	"Style.horizontal_align": {axis: across},
	"Style.vertical_align":   {axis: down},
	"Style.text_align":       {axis: across},
	"Style.x":                {form: Offset},
	"Style.y":                {form: Offset},
	"Style.gradient":         {form: Blend},
	"Style.clip":             {form: Cut},
	"Style.transition":       {form: Motion},
	"Style.overflow_x": {or: "overflow", beside: []*Property{
		{Name: "overflow", Form: Named, Doc: "Overflow decides what children that do not fit do, across and down."},
	}},
	"Style.overflow_y": {or: "overflow"},
	"Style.transform": {form: Moved, hidden: true, beside: []*Property{
		{Name: "translate", Form: Pair, Doc: "Translate moves the element as drawn by [x, y] pixels."},
		{Name: "scale", Form: Factor, Doc: "Scale scales the element as drawn: one factor, or [x, y]."},
		{Name: "rotate", Form: Plain, Doc: "Rotate turns the element clockwise, in degrees."},
		{Name: "origin", Form: Pair, Doc: "Origin is the point the element scales and turns about, as [x, y] percents of\n" +
			"its size; unset is its center."},
	}},
}

// handlers holds the events each element and record tells the mod of. A press or
// a change is one message for every element, so the schema cannot say which
// element raises what.
var handlers = map[string][]*Handler{
	"button": {{Name: "press", Slot: "press", Doc: "OnPress runs with the player who pressed the button."}},
	"entry": {{Name: "change", Slot: "text", Arguments: []Argument{{"text", "string"}},
		Doc: "OnChange runs with the text the player typed."}},
	"slider": {
		{Name: "change", Slot: "number", Arguments: []Argument{{"value", "float"}}, Doc: "OnChange runs with the number the player dragged to."},
		{Name: "wheel", Slot: "wheel", Arguments: []Argument{{"wheel", "Wheel"}},
			Doc: "OnWheel runs with each wheel step and its pointer anchor while the slider is\nenabled."},
	},
	"toggle": {{Name: "change", Slot: "on", Arguments: []Argument{{"on", "bool"}}, Doc: "OnChange runs as the player checks or clears the box."}},
	"dropdown": {{Name: "change", Slot: "choice", Arguments: []Argument{{"index", "index"}},
		Doc: "OnChange runs with the index of the option the player picked."}},
	"range": {
		{Name: "change", Slot: "hold", Arguments: []Argument{{"values", "values"}},
			Doc: "OnChange runs with every handle's value, in order, when the player lets go of\na handle."},
		{Name: "hold", Slot: "hold", Arguments: []Argument{{"handle", "string"}, {"phase", "ActionPhase"}},
			Doc: "OnHold runs as the player takes a handle, lets it go, or loses it to a stock\noverlay, with the handle's name."},
		{Name: "move", Slot: "hold", Arguments: []Argument{{"values", "values"}},
			Doc: "OnMove runs with every handle's value while the player drags one, at most ten\n" +
				"times a second, so the mod can preview where the hold would land. A mod that\n" +
				"previews shows its own values again when a hold is cancelled."},
	},
	"list": {{Name: "change", Slot: "row", Arguments: []Argument{{"key", "string"}}, Doc: "OnChange runs with the key of the row the player chose."}},
	"layout": {{Name: "action", Slot: "action", Arguments: []Argument{{"action", "string"}, {"payload", "json"}},
		Doc: "OnAction hears each press the layout's script sends with Modlock.press: its\naction and its JSON payload."}},
	"documentInput": {
		{Name: "submit", Slot: "document", Required: true, Arguments: []Argument{{"text", "string"}},
			Doc: "OnSubmit receives each document that arrives whole."},
		{Name: "failure", Slot: "document", Arguments: []Argument{{"failure", "DocumentFailure"}},
			Doc: "OnFailure receives each submission that ended without a document, so the mod\n" +
				"can tell the player. The failure is unset when a newer host gives a reason\n" +
				"the library does not name."},
	},
	"Binding": {{Name: "press", Slot: "bound", Doc: "OnPress runs with the player who pressed the panel."}},
}
