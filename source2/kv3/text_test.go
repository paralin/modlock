package kv3

import (
	"reflect"
	"testing"
)

// TestDecodeText reads each kind of value the tools write.
func TestDecodeText(t *testing.T) {
	const text = `<!-- kv3 encoding:text -->
{
	// A comment.
	name = resource_name:"materials/a \"b\".vmat"
	"quoted key" = [ 1, -2.5, 1e3, ]
	on = true
	none = null
	bytes = #[ 01 ff ]
	lines = """
two
lines"""
	inner = { hex = 0x10 }
}`
	want := map[string]any{
		"name":       `materials/a "b".vmat`,
		"quoted key": []any{int64(1), -2.5, 1000.0},
		"on":         true,
		"none":       nil,
		"bytes":      Blob{Size: 2, Data: []byte{1, 255}},
		"lines":      "two\nlines",
		"inner":      map[string]any{"hex": int64(16)},
	}
	got, err := DecodeText([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v", got)
	}

	// Text cut short is an error, never a panic.
	for n := range len(text) {
		_, _ = DecodeText([]byte(text[:n]))
	}
}
