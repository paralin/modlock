package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"

	"github.com/pkg/errors"
)

// Tool describes a tool to a client.
type Tool struct {
	// Name is what a client calls the tool by.
	Name string
	// Title is a short name for a person.
	Title string
	// Description tells the client's model what the tool does and when to
	// use it.
	Description string
	// ReadOnly is set for a tool that changes nothing.
	ReadOnly bool
	// Destructive is set for a tool that ends or overwrites something, which
	// a client may ask a person about first.
	Destructive bool
}

// tool is a tool with its handler.
type tool struct {
	Tool
	// input describes the arguments.
	input *schema
	// call checks and reads the arguments, then runs the tool.
	call func(ctx context.Context, arguments json.RawMessage) (*Result, error)
}

// AddTool adds a tool that takes A, a struct whose fields are the arguments.
// Each field's json tag names it, and omitempty makes it optional. A doc tag
// describes it, an enum tag lists its values apart by commas, and min and max
// tags bound a number. An error call returns becomes a failed result, whose
// text the client's model reads.
func AddTool[A any](s *Server, described Tool, call func(ctx context.Context, arguments A) (*Result, error)) {
	input := describe(reflect.TypeFor[A]())
	s.tools = append(s.tools, &tool{Tool: described, input: input, call: func(ctx context.Context, raw json.RawMessage) (*Result, error) {
		// Check the arguments before reading them, for errors that name the
		// argument at fault.
		if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
			raw = json.RawMessage("{}")
		}
		if err := input.check(raw); err != nil {
			return nil, err
		}
		var arguments A
		if err := json.Unmarshal(raw, &arguments); err != nil {
			return nil, errors.Wrap(err, "read the arguments")
		}
		return call(ctx, arguments)
	}})
}

// listed returns the tool as tools/list describes it.
func (t *tool) listed() any {
	return map[string]any{
		"name":        t.Name,
		"title":       t.Title,
		"description": t.Description,
		"inputSchema": t.input,
		"annotations": map[string]any{
			"title":           t.Title,
			"readOnlyHint":    t.ReadOnly,
			"destructiveHint": t.Destructive,
			"openWorldHint":   false,
		},
	}
}

// Result is what a tool returns.
type Result struct {
	// Content is the result's text and pictures.
	Content []Content
	// IsError is set when the tool failed, and its text says why.
	IsError bool
}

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

// Text returns a result of one text.
func Text(text string) *Result {
	return (&Result{}).AddText(text)
}

// JSON returns a result whose text is value as JSON.
func JSON(value any) (*Result, error) {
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
