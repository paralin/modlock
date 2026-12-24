package schema

// Codec is what one script library encodes or decodes itself.
type Codec struct {
	// Messages are its messages in schema order.
	Messages []*Message
	// Enums are the enums only its handwritten part names, in schema order.
	Enums []*Enum
}
