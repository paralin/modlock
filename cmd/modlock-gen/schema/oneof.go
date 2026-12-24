package schema

// Oneof is one oneof of a message.
type Oneof struct {
	// Name is the oneof's name in the schema.
	Name string
	// Doc is its comment.
	Doc string
	// Fields are its cases.
	Fields []*Field
	// Message is the message that declares it.
	Message *Message
}

// Keyed reports whether o belongs to a union two of whose cases share a
// JavaScript typeof, such as an int32 and a float. TypeScript, Luau and Python
// cannot tell those cases apart by value, so a mod passes a record holding one
// case by its name; Go still takes any of its cases' types.
func (o *Oneof) Keyed() bool {
	return o.Message.IsUnion() && o.SharedKind() != ""
}

// SharedKind returns a JavaScript typeof two of o's cases share, or empty.
func (o *Oneof) SharedKind() string {
	seen := map[string]bool{}
	for _, f := range o.Fields {
		kind := f.TypeOf()
		if seen[kind] {
			return kind
		}
		seen[kind] = true
	}
	return ""
}
