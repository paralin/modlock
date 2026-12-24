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
	s.add(&tool{Tool: described, input: input, call: func(ctx context.Context, raw json.RawMessage) (*Result, error) {
		// Check the arguments before reading them, for errors that name the
		// argument at fault.
		if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
			raw = json.RawMessage("{}")
		}
		if err := input.check(raw); err != nil {
			return nil, err
		}

		// Read them and run the tool.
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
