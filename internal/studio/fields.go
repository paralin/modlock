package studio

import (
	"github.com/paralin/modlock/source2/kv3"
	"github.com/paralin/modlock/source2/resource"
	"github.com/pkg/errors"
)

// fields is one decoded KeyValues3 object. A field that is missing or holds
// another kind of value reads as its kind's zero, and so does every field of a
// nil object.
type fields map[string]any

// asFields returns a decoded value as an object, or nil for any other kind.
func asFields(value any) fields {
	object, _ := value.(map[string]any)
	return object
}

// text returns a string field.
func (f fields) text(key string) string { return asString(f[key]) }

// number returns a number field.
func (f fields) number(key string) float64 { return kv3.Number(f[key]) }

// is reports whether a field is true.
func (f fields) is(key string) bool { return f[key] == true }

// list returns a list field's values.
func (f fields) list(key string) []any { return kv3.List(f[key]) }

// object returns an object field.
func (f fields) object(key string) fields { return asFields(f[key]) }

// objects returns a list field's objects, with nil for each other value, so
// each keeps its place.
func (f fields) objects(key string) []fields {
	list := f.list(key)
	out := make([]fields, len(list))
	for i, item := range list {
		out[i] = asFields(item)
	}
	return out
}

// asString returns a decoded value as text, or empty for any other kind.
func asString(value any) string {
	text, _ := value.(string)
	return text
}

// decodeBlock decodes the KeyValues3 block at index.
func decodeBlock(blocks []resource.Block, index int) (fields, error) {
	if index < 0 || index >= len(blocks) {
		return nil, errors.Errorf("no block %d", index)
	}
	value, err := kv3.Decode(blocks[index].Data)
	return asFields(value), err
}

// decodeTag decodes the first KeyValues3 block tagged tag.
func decodeTag(blocks []resource.Block, tag string) (fields, error) {
	data, ok := resource.Find(blocks, tag)
	if !ok {
		return nil, errors.Errorf("no %s block", tag)
	}
	value, err := kv3.Decode(data)
	return asFields(value), err
}
