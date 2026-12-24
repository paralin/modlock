package schema

// Record is a message a mod writes, such as a style.
type Record struct {
	// Name is its name in the libraries.
	Name string
	// Doc is its comment.
	Doc string
	// Message is the message it encodes to.
	Message *Message
	// Properties are its properties in schema order.
	Properties []*Property
	// Handlers are the events it tells the mod of.
	Handlers []*Handler
}

// without returns record without the properties and handlers missing names.
func (record *Record) without(missing map[string]bool) *Record {
	// Keep the original whole for the libraries that lack nothing.
	record = new(*record)
	record.Properties = filter(record.Properties, func(p *Property) bool { return !missing[record.Name+"."+p.Name] })
	record.Handlers = filter(record.Handlers, func(h *Handler) bool { return !missing[record.Name+".on_"+h.Name] })
	return record
}
