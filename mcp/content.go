package mcp

// Content is one piece of text, or one picture.
type Content struct {
	// Type is text or image.
	Type string `json:"type"`
	// Text is the text.
	Text string `json:"text,omitempty"`
	// Data is the picture's file, which travels as base64.
	Data []byte `json:"data,omitempty"`
	// MimeType is the picture's type.
	MimeType string `json:"mimeType,omitempty"`
}
