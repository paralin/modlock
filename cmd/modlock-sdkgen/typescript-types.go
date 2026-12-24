package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/aperturerobotics/protobuf-go-lite/types/descriptorpb"
)

// writeTypes writes the enums and message types in schema order, each with
// the conversions its directions need.
func (w *tsWriter) writeTypes() error {
	for e := range w.enums {
		w.writeEnum(e)
	}
	for m := range w.messages {
		if mapped(m) != "" {
			continue
		}
		if m.isUnion() {
			if err := w.writeUnion(m); err != nil {
				return err
			}
			continue
		}
		if err := w.writeInterface(m); err != nil {
			return err
		}
	}
	return nil
}

// writeEnum writes an enum as a union of its value names, with the table
// that encodes them when a mod writes it and the table that decodes them
// when a mod reads it.
func (w *tsWriter) writeEnum(e *enum) {
	// Declare the names and the conversion tables each direction needs.
	writeDoc(&w.out, "", e.doc)
	fmt.Fprintf(&w.out, "export type %s =\n", e.name)
	for _, v := range e.named() {
		fmt.Fprintf(&w.out, "  | '%s'\n", e.valueName(v))
	}
	w.out.WriteString("\n")
	if w.enumsIn[e] {
		fmt.Fprintf(&w.out, "/** %sValues encodes each %s. */\n", lowerCamel(e.name), e.name)
		fmt.Fprintf(&w.out, "const %sValues: Record<%s, %s> = {\n", lowerCamel(e.name), e.name, w.pb(e.file, e.name))
		for _, v := range e.named() {
			fmt.Fprintf(&w.out, "  %s: %d,\n", e.valueName(v), v.number)
		}
		w.out.WriteString("}\n\n")
	}
	if w.enumsOut[e] {
		fmt.Fprintf(&w.out, "/** %sNames decodes each %s; an unknown value has no name. */\n", lowerCamel(e.name), e.name)
		fmt.Fprintf(&w.out, "const %sNames: Partial<Record<number, %s>> = {\n", lowerCamel(e.name), e.name)
		for _, v := range e.named() {
			fmt.Fprintf(&w.out, "  %d: '%s',\n", v.number, e.valueName(v))
		}
		w.out.WriteString("}\n\n")
	}
}

// writeUnion writes a message holding only a oneof as a union type, with
// its conversions.
func (w *tsWriter) writeUnion(m *message) error {
	// Keyed unions keep their discriminator in the public object shape.
	o := m.oneofs[0]
	if o.keyed {
		w.writeKeyedUnion(m)
		return nil
	}

	// Bare unions expose the selected value and convert it at the boundary.
	writeDoc(&w.out, "", m.doc)
	fmt.Fprintf(&w.out, "export type %s = %s\n\n", m.name, w.oneofType(o))
	if w.inputs[m] {
		value, err := w.oneofValue(o, "value")
		if err != nil {
			return err
		}
		fmt.Fprintf(&w.out, "/** to%s encodes %s. */\n", m.name, article(m.name))
		fmt.Fprintf(&w.out, "function to%s(value: %s): %s {\n  return { %s: %s }\n}\n\n", m.name, m.name, w.pb(m.file, m.name), lowerCamel(o.name), value)
	}
	if w.outputs[m] {
		fmt.Fprintf(&w.out, "/** from%s decodes %s, or undefined when it holds none. */\n", m.name, article(m.name))
		fmt.Fprintf(&w.out, "function from%s(message: %s | undefined): %s | undefined {\n", m.name, w.pb(m.file, m.name), m.name)
		fmt.Fprintf(&w.out, "  const value = message?.%s\n", lowerCamel(o.name))
		w.out.WriteString("  if (value === undefined || value.case === undefined) return undefined\n")
		var cases []string
		for _, f := range o.fields {
			if read := w.fromValue(f, "value.value"); read != "value.value" {
				cases = append(cases, fmt.Sprintf("    case '%s':\n      return %s\n", lowerCamel(f.name), read))
			}
		}
		if len(cases) != 0 {
			w.out.WriteString("  switch (value.case) {\n" + strings.Join(cases, "") + "  }\n")
		}
		w.out.WriteString("  return value.value\n}\n\n")
	}
	return nil
}

// writeKeyedUnion writes a keyed union as a union of objects that each hold
// one case by its name, with its conversions.
func (w *tsWriter) writeKeyedUnion(m *message) {
	// Keep each case in an object so its name distinguishes equal value types.
	o := m.oneofs[0]
	writeDoc(&w.out, "", m.doc)
	fmt.Fprintf(&w.out, "export type %s =\n", m.name)
	for _, f := range o.fields {
		fmt.Fprintf(&w.out, "  | { readonly %s: %s }\n", lowerCamel(f.name), w.tsBase(f))
	}
	w.out.WriteString("\n")
	if w.inputs[m] {
		fmt.Fprintf(&w.out, "/** to%s encodes %s. */\n", m.name, article(m.name))
		fmt.Fprintf(&w.out, "function to%s(value: %s): %s {\n", m.name, m.name, w.pb(m.file, m.name))
		last := o.fields[len(o.fields)-1]
		for _, f := range o.fields {
			name := lowerCamel(f.name)
			encoded := fmt.Sprintf("{ %s: { case: '%s', value: %s } }", lowerCamel(o.name), name, w.toValue(f, "value."+name))
			if f == last {
				fmt.Fprintf(&w.out, "  return %s\n", encoded)
				continue
			}
			fmt.Fprintf(&w.out, "  if ('%s' in value) return %s\n", name, encoded)
		}
		w.out.WriteString("}\n\n")
	}
	if w.outputs[m] {
		fmt.Fprintf(&w.out, "/** from%s decodes %s, or undefined when it holds none. */\n", m.name, article(m.name))
		fmt.Fprintf(&w.out, "function from%s(message: %s | undefined): %s | undefined {\n", m.name, w.pb(m.file, m.name), m.name)
		fmt.Fprintf(&w.out, "  const value = message?.%s\n  switch (value?.case) {\n", lowerCamel(o.name))
		for _, f := range o.fields {
			name := lowerCamel(f.name)
			fmt.Fprintf(&w.out, "    case '%s':\n      return { %s: %s }\n", name, name, w.fromValue(f, "value.value"))
		}
		w.out.WriteString("  }\n  return undefined\n}\n\n")
	}
}

// writeInterface writes a message as an interface, with the conversions its
// directions need.
func (w *tsWriter) writeInterface(m *message) error {
	// Describe the public fields, preserving readonly output values.
	outputOnly := w.outputs[m] && !w.inputs[m]
	readonly := ""
	if outputOnly {
		readonly = "readonly "
	}
	fields := w.interfaceFields(m)
	writeDoc(&w.out, "", m.doc)
	fmt.Fprintf(&w.out, "export interface %s {\n", m.name)
	for _, f := range fields {
		if o := f.oneof; o != nil {
			if o.fields[0] == f {
				writeDoc(&w.out, "  ", fieldDoc(m, rename(o.doc, camel(o.name), lowerCamel(o.name))))
				fmt.Fprintf(&w.out, "  %s%s?: %s\n", readonly, lowerCamel(o.name), w.oneofType(o))
			}
			continue
		}
		writeDoc(&w.out, "  ", fieldDoc(m, f.doc))
		mark := ""
		if f.optional || (f.repeated && !outputOnly) || (f.enum != nil && !f.repeated && w.outputs[m]) {
			mark = "?"
		}
		fieldType := w.tsType(f)
		if w.inputs[m] {
			fieldType = w.tsInput(f)
		}
		fmt.Fprintf(&w.out, "  %s%s%s: %s\n", readonly, lowerCamel(f.name), mark, fieldType)
	}
	w.out.WriteString("}\n\n")

	// Convert public inputs into their wire representation when needed.
	if w.inputs[m] && w.converts(m) {
		fmt.Fprintf(&w.out, "/** to%s encodes %s. */\n", m.name, article(m.name))
		fmt.Fprintf(&w.out, "function to%s(value: %s): %s {\n  return {\n", m.name, m.name, w.pb(m.file, m.name))
		for _, f := range fields {
			if o := f.oneof; o != nil {
				if o.fields[0] == f {
					name := "value." + lowerCamel(o.name)
					encoded, err := w.oneofValue(o, name)
					if err != nil {
						return err
					}
					fmt.Fprintf(&w.out, "    %s: %s === undefined ? undefined : %s,\n", lowerCamel(o.name), name, encoded)
				}
				continue
			}
			fmt.Fprintf(&w.out, "    %s: %s,\n", lowerCamel(f.name), w.toField(f, "value."+lowerCamel(f.name)))
		}
		w.out.WriteString("  }\n}\n\n")
	}
	if w.outputs[m] {
		fmt.Fprintf(&w.out, "/** from%s decodes %s. */\n", m.name, article(m.name))
		fmt.Fprintf(&w.out, "function from%s(message: %s): %s {\n  return {\n", m.name, w.pb(m.file, m.name), m.name)
		for _, f := range fields {
			if o := f.oneof; o != nil {
				if o.fields[0] == f {
					// Decode the selected case before erasing its wire
					// discriminator. A case that needs no conversion passes its
					// value through; when every case converts, nothing is left
					// to pass, and the plain value would widen the union.
					name := "message." + lowerCamel(o.name)
					decoded := "undefined"
					for _, c := range o.fields {
						if w.fromValue(c, "v") == "v" {
							decoded = name + "?.value"
						}
					}
					for _, c := range o.fields {
						if w.fromValue(c, "v") != "v" {
							decoded = fmt.Sprintf("%s?.case === %q ? %s : (%s)", name, lowerCamel(c.name), w.fromValue(c, name+".value"), decoded)
						}
					}
					fmt.Fprintf(&w.out, "    %s: %s,\n", lowerCamel(o.name), decoded)
				}
				continue
			}
			fmt.Fprintf(&w.out, "    %s: %s,\n", lowerCamel(f.name), w.fromField(f, "message."+lowerCamel(f.name)))
		}
		w.out.WriteString("  }\n}\n\n")
		w.writeConstructor(m)
	}
	return nil
}

// writeConstructor writes the value beside an output message's interface
// whose of builds one, as a test that feeds a handler without the host does.
// Each field the caller leaves out takes the value the decoder gives a
// message that omits it, so a fixture built with of keeps compiling when the
// schema adds a field, while readers keep their fields required.
func (w *tsWriter) writeConstructor(m *message) {
	// Decode an empty message for the values of the fields left out.
	fmt.Fprintf(&w.out, "/** %s holds the constructor of %s. */\n", m.name, article(m.name))
	fmt.Fprintf(&w.out, "export const %s = {\n", m.name)
	writeDoc(&w.out, "  ", constructorDoc(m))
	fmt.Fprintf(&w.out, "  of(fields: Partial<%s> = {}): %s {\n", m.name, m.name)
	fmt.Fprintf(&w.out, "    return { ...from%s({}), ...fields }\n  },\n}\n\n", m.name)
}

// interfaceFields returns the fields of m a mod sees.
func (w *tsWriter) interfaceFields(m *message) []*field {
	var fields []*field
	for _, f := range m.fields {
		if f != w.omitted[m] {
			fields = append(fields, f)
		}
	}
	return fields
}

// converts reports whether encoding a value of m changes it, so m needs a
// to function. A repeated field converts because a mod may pass a read-only
// array, which the encoder copies.
func (w *tsWriter) converts(m *message) bool {
	if m.isUnion() {
		return true
	}
	if w.omitted[m] != nil || len(m.oneofs) != 0 {
		return true
	}
	for _, f := range m.fields {
		if f.repeated || w.toValue(f, "v") != "v" {
			return true
		}
	}
	return false
}

// oneofType returns the union of the types of o's cases.
func (w *tsWriter) oneofType(o *oneof) string {
	var types []string
	for _, f := range o.fields {
		types = append(types, w.tsBase(f))
	}
	return strings.Join(types, " | ")
}

// oneofValue returns the expression that encodes value, of one of o's
// cases' types, as o's wire form. Each case must differ in its typeof.
func (w *tsWriter) oneofValue(o *oneof, value string) (string, error) {
	seen := map[string]bool{}
	expr := "undefined"
	for _, f := range slices.Backward(o.fields) {
		// Every JavaScript type selects one public arm.
		kind := f.typeOf()
		if seen[kind] {
			return "", fmt.Errorf("oneof %s has two cases of typeof %s", o.name, kind)
		}
		seen[kind] = true

		// Preserve that arm's layout when scriptc converts it to the wire record.
		encoded := fmt.Sprintf("{ case: '%s' as const, value: %s }", lowerCamel(f.name), w.toValue(f, fmt.Sprintf("(%s as %s)", value, w.tsBase(f))))
		expr = fmt.Sprintf("typeof %s === '%s' ? %s : %s", value, kind, encoded, expr)
	}
	return expr, nil
}

// tsType returns the TypeScript type of a field, repeated or not.
func (w *tsWriter) tsType(f *field) string {
	if f.repeated {
		return w.tsBase(f) + "[]"
	}
	return w.tsBase(f)
}

// tsInput returns the TypeScript type a mod passes for a field, which takes a
// read-only array for a repeated one.
func (w *tsWriter) tsInput(f *field) string {
	if f.repeated {
		return "readonly " + w.tsBase(f) + "[]"
	}
	return w.tsBase(f)
}

// tsBase returns the TypeScript type of one value of a field.
func (w *tsWriter) tsBase(f *field) string {
	if c := f.holds(); c != nil {
		return c.name
	}
	switch {
	case f.message != nil:
		if name := mapped(f.message); name != "" {
			return name
		}
		return f.message.name
	case f.enum != nil:
		return f.enum.name
	case f.kind == descriptorpb.FieldDescriptorProto_TYPE_BOOL:
		return "boolean"
	case f.kind == descriptorpb.FieldDescriptorProto_TYPE_STRING:
		return "string"
	case f.kind == descriptorpb.FieldDescriptorProto_TYPE_BYTES:
		return "Uint8Array"
	case f.is64():
		return "bigint"
	}
	return "number"
}

// zero returns the TypeScript value of an unset scalar field.
func zero(f *field) string {
	switch {
	case f.kind == descriptorpb.FieldDescriptorProto_TYPE_BOOL:
		return "false"
	case f.kind == descriptorpb.FieldDescriptorProto_TYPE_STRING:
		return "''"
	case f.kind == descriptorpb.FieldDescriptorProto_TYPE_BYTES:
		return "new Uint8Array()"
	case f.is64():
		return "0n"
	}
	return "0"
}

// fromValue returns the expression that decodes value, one present wire
// value of f.
func (w *tsWriter) fromValue(f *field, value string) string {
	// Restore class identities and enum names before handling message values.
	switch c := f.holds(); {
	case c != nil && c.interned:
		return fmt.Sprintf("%s.of(%s)", c.name, value)
	case c != nil:
		return fmt.Sprintf("new %s(%s)", c.name, value)
	}
	if f.enum != nil {
		return fmt.Sprintf("%sNames[%s]", lowerCamel(f.enum.name), value)
	}
	if f.message == nil {
		return value
	}
	switch mapped(f.message) {
	case "Vector":
		return fmt.Sprintf("vector(%s)", value)
	case "Angles":
		return fmt.Sprintf("angles(%s)", value)
	}
	return fmt.Sprintf("from%s(%s)", f.message.name, value)
}

// fromField returns the expression that decodes value, the wire field f,
// filling an unset field with its zero.
func (w *tsWriter) fromField(f *field, value string) string {
	switch {
	case f.repeated && (f.enum != nil || f.message != nil && f.message.isUnion()):
		return fmt.Sprintf("known(%s, (v) => %s)", value, w.fromValue(f, "v"))
	case f.repeated:
		if read := w.fromValue(f, "v"); read != "v" {
			return fmt.Sprintf("(%s ?? []).map((v) => %s)", value, read)
		}
		return value + " ?? []"
	case f.optional:
		if read := w.fromValue(f, value); read != value {
			return fmt.Sprintf("%s === undefined ? undefined : %s", value, read)
		}
		return value
	case f.message != nil && f.message.isUnion():
		return w.fromValue(f, value)
	case f.message != nil && mapped(f.message) != "":
		return w.fromValue(f, value)
	case f.message != nil:
		return w.fromValue(f, value+" ?? {}")
	}
	return w.fromValue(f, value+" ?? "+zero(f))
}

// toValue returns the expression that encodes value, one value of f.
func (w *tsWriter) toValue(f *field, value string) string {
	if c := f.holds(); c != nil {
		return value + "." + c.keyed().key
	}
	switch {
	case f.enum != nil:
		return fmt.Sprintf("%sValues[%s]", lowerCamel(f.enum.name), value)
	case f.message != nil && mapped(f.message) == "" && w.converts(f.message):
		return fmt.Sprintf("to%s(%s)", f.message.name, value)
	case f.kind == descriptorpb.FieldDescriptorProto_TYPE_INT32:
		return fmt.Sprintf("int32(%s)", value)
	case f.hero:
		return fmt.Sprintf("heroName(%s)", value)
	}
	return value
}

// toField returns the expression that encodes value, the field f, which may
// be undefined when f may be omitted.
func (w *tsWriter) toField(f *field, value string) string {
	encoded := w.toValue(f, "v")
	switch {
	case f.repeated && encoded != "v":
		return fmt.Sprintf("%s?.map((v) => %s)", value, encoded)
	case f.repeated:
		return value + "?.slice()"
	case f.optional && encoded != "v":
		return fmt.Sprintf("%s === undefined ? undefined : %s", value, w.toValue(f, value))
	}
	return w.toValue(f, value)
}
