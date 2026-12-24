package mcp

import (
	"bytes"
	"encoding/json"

	"github.com/pkg/errors"
)

// Result is what a tool returns.
type Result struct {
	// Content is the result's text and pictures.
	Content []Content
	// IsError is set when the tool failed, and its text says why.
	IsError bool
}

// Text returns a result of one text.
func Text(text string) *Result {
	return (&Result{}).AddText(text)
}

// JSON returns a result whose text is value as JSON.
func JSON(value any) (*Result, error) {
	// Write &, < and > as they are, since no page shows the text.
	var text bytes.Buffer
	encoder := json.NewEncoder(&text)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, errors.Wrap(err, "encode the result")
	}
	return Text(string(bytes.TrimSpace(text.Bytes()))), nil
}

// AddText adds text to the result and returns the result. An empty text says
// so, because a client may drop a text with nothing in it.
func (r *Result) AddText(text string) *Result {
	if text == "" {
		text = "(empty)"
	}
	r.Content = append(r.Content, Content{Type: "text", Text: text})
	return r
}

// AddImage adds a picture's file to the result and returns the result.
func (r *Result) AddImage(mimeType string, data []byte) *Result {
	r.Content = append(r.Content, Content{Type: "image", Data: data, MimeType: mimeType})
	return r
}
