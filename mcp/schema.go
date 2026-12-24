package mcp

import (
	"bytes"
	"encoding/json"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/pkg/errors"
)

// schema is the JSON Schema of a tool's arguments.
type schema struct {
	Type        string `json:"type"`
	Description string `json:"description,omitempty"`
	// Properties are an object's fields. An object with none of its own is a
	// map, whose values Additional describes.
	Properties map[string]*schema `json:"properties,omitempty"`
	Required   []string           `json:"required,omitempty"`
	Additional any                `json:"additionalProperties,omitempty"`
	// Items describes an array's elements, of which there are MinItems to
	// MaxItems.
	Items    *schema `json:"items,omitempty"`
	MinItems *int    `json:"minItems,omitempty"`
	MaxItems *int    `json:"maxItems,omitempty"`
	// Enum lists a string's values, and Minimum and Maximum bound a number.
	Enum    []string `json:"enum,omitempty"`
	Minimum *float64 `json:"minimum,omitempty"`
	Maximum *float64 `json:"maximum,omitempty"`
}

// describe returns the schema of t. It panics on a type no tool takes, which
// is a mistake in the tool.
func describe(t reflect.Type) *schema {
	switch t.Kind() {
	case reflect.Pointer:
		return describe(t.Elem())
	case reflect.String:
		return &schema{Type: "string"}
	case reflect.Bool:
		return &schema{Type: "boolean"}
	case reflect.Int, reflect.Int32, reflect.Int64:
		return &schema{Type: "integer"}
	case reflect.Uint, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return &schema{Type: "integer", Minimum: new(float64)}
	case reflect.Float32, reflect.Float64:
		return &schema{Type: "number"}
	case reflect.Slice:
		return &schema{Type: "array", Items: describe(t.Elem())}
	case reflect.Array:
		length := t.Len()
		return &schema{Type: "array", Items: describe(t.Elem()), MinItems: &length, MaxItems: &length}
	case reflect.Map:
		return &schema{Type: "object", Additional: describe(t.Elem())}
	case reflect.Struct:
		return describeStruct(t)
	default:
		panic("mcp: a tool cannot take a " + t.String())
	}
}

// describeStruct returns the schema of a struct's fields from their tags.
func describeStruct(t reflect.Type) *schema {
	object := &schema{Type: "object", Properties: map[string]*schema{}, Additional: false}
	for i := range t.NumField() {
		// Describe the field.
		field := t.Field(i)
		name, options, _ := strings.Cut(field.Tag.Get("json"), ",")
		property := describe(field.Type)
		property.Description = field.Tag.Get("doc")
		if enum := field.Tag.Get("enum"); enum != "" {
			property.Enum = strings.Split(enum, ",")
		}
		property.Minimum = bound(field, "min", property.Minimum)
		property.Maximum = bound(field, "max", nil)

		// Name it, and require it unless it may be left out.
		object.Properties[name] = property
		if options != "omitempty" {
			object.Required = append(object.Required, name)
		}
	}
	return object
}

// bound returns the number in a field's tag, or otherwise without one.
func bound(field reflect.StructField, tag string, otherwise *float64) *float64 {
	text, ok := field.Tag.Lookup(tag)
	if !ok {
		return otherwise
	}
	value, err := strconv.ParseFloat(text, 64)
	if err != nil {
		panic("mcp: " + field.Name + " has a bad " + tag + " tag")
	}
	return &value
}

// check returns why the arguments in raw do not fit the schema, naming the
// argument at fault.
func (s *schema) check(raw []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return errors.Wrap(err, "read the arguments")
	}
	return s.checkValue("", value)
}

// checkValue checks the value at path, which is empty for the arguments
// themselves.
func (s *schema) checkValue(path string, value any) error {
	at := path
	if at == "" {
		at = "the arguments"
	}
	switch value := value.(type) {
	case map[string]any:
		if s.Type == "object" {
			return s.checkObject(path, value)
		}
	case []any:
		if s.Type != "array" {
			break
		}
		if s.MinItems != nil && len(value) != *s.MinItems {
			return errors.Errorf("%s takes %d items, not %d", at, *s.MinItems, len(value))
		}
		for i, item := range value {
			if err := s.Items.checkValue(at+"["+strconv.Itoa(i)+"]", item); err != nil {
				return err
			}
		}
		return nil
	case string:
		if s.Type != "string" {
			break
		}
		if s.Enum != nil && !slices.Contains(s.Enum, value) {
			return errors.Errorf("%s must be one of %s, not %q", at, strings.Join(s.Enum, ", "), value)
		}
		return nil
	case bool:
		if s.Type == "boolean" {
			return nil
		}
	case json.Number:
		if s.Type == "integer" || s.Type == "number" {
			return s.checkNumber(at, value)
		}
	}
	article := "a "
	if strings.ContainsRune("aio", rune(s.Type[0])) {
		article = "an "
	}
	return errors.New(at + " must be " + article + s.Type)
}

// checkObject checks an object's fields. A null stands for a field left out.
func (s *schema) checkObject(path string, object map[string]any) error {
	// Find what is missing.
	for _, name := range s.Required {
		if object[name] == nil {
			return errors.Errorf("%s is missing", join(path, name))
		}
	}

	// Check each field in a fixed order, so the same mistake reads the same.
	names := make([]string, 0, len(object))
	for name := range object {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		property, ok := s.Properties[name]
		if values, isMap := s.Additional.(*schema); isMap {
			property, ok = values, true
		}
		if !ok {
			return errors.Errorf("there is no argument %s", join(path, name))
		}
		if object[name] == nil {
			continue
		}
		if err := property.checkValue(join(path, name), object[name]); err != nil {
			return err
		}
	}
	return nil
}

// checkNumber checks a number's kind and bounds.
func (s *schema) checkNumber(at string, text json.Number) error {
	value, err := text.Float64()
	if err != nil {
		return errors.Errorf("%s is out of range", at)
	}
	if s.Type == "integer" {
		if _, err := text.Int64(); err != nil {
			return errors.Errorf("%s must be an integer", at)
		}
	}
	least, most := math.Inf(-1), math.Inf(1)
	if s.Minimum != nil {
		least = *s.Minimum
	}
	if s.Maximum != nil {
		most = *s.Maximum
	}
	switch {
	case value < least:
		return errors.Errorf("%s must be at least %g", at, least)
	case value > most:
		return errors.Errorf("%s must be at most %g", at, most)
	}
	return nil
}

// join names a field of the value at path.
func join(path, name string) string {
	if path == "" {
		return name
	}
	return path + "." + name
}
