package main

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/aperturerobotics/protobuf-go-lite/types/descriptorpb"
)

// TestOutputConstructorsAbsorbNewFields adds a scalar to an output message,
// as a Modlock release that extends an event does, and checks each library a
// mod's test builds that event with. Readers keep the new field required,
// since the decoder always fills it, and the message's constructor takes
// every field as optional and fills the ones left out through the decoder,
// so a fixture built with it keeps compiling.
func TestOutputConstructorsAbsorbNewFields(t *testing.T) {
	b := bindSchema(t, func(set *descriptorpb.FileDescriptorSet) {
		addField(t, set, "PlayerControllers", "added_note")
	})

	checks := []struct {
		write func(*bindings) ([]byte, error)
		want  []string
	}{
		{writeTypeScript, []string{
			`(?s)export interface PlayerControllers \{[^}]*\n  readonly addedNote: string\n`,
			`(?s)function fromPlayerControllers\(.*?\n    addedNote: message\.addedNote \?\? '',\n`,
			`export const PlayerControllers = \{\n(?:  .*\n)*  of\(fields: Partial<PlayerControllers> = \{\}\): PlayerControllers \{\n    return \{ \.\.\.fromPlayerControllers\(\{\}\), \.\.\.fields \}\n`,
		}},
		{writePython, []string{
			`(?s)class PlayerControllers:\n.*?\n    added_note: str = ""\n` +
				`.*?\n    def of\(cls, \*\*fields: Any\) -> Self:\n.*?\n        return dataclasses\.replace\(wire\.decode\(_SCHEMA, "PlayerControllers", b""\), \*\*fields\)\n`,
		}},
		{writeLuau, []string{
			`export type PlayerControllers = \{\n(?:\t.*\n)*?\taddedNote: string,\n`,
			`(?s)modlock\.PlayerControllers = \{\n.*?\tof = function\(fields: \{\n(?:\t\t.*\n)*?\t\taddedNote: string\?,\n\t\}\?\): PlayerControllers\n` +
				`\t\tlocal value = wire\.decode\(schema, "PlayerControllers", ""\)\n`,
		}},
	}
	for _, c := range checks {
		out, err := c.write(b)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range c.want {
			if !regexp.MustCompile(want).Match(out) {
				t.Errorf("the generated library lacks %s", want)
			}
		}
	}
}

// TestNoLibraryCallsADeprecatedMethod checks that the host still answers each
// method the schema marks deprecated, which a published mod may call, and that
// no library calls one.
func TestNoLibraryCallsADeprecatedMethod(t *testing.T) {
	// Find the deprecated methods.
	var deprecated []string
	b := bindSchema(t, func(set *descriptorpb.FileDescriptorSet) {
		for _, file := range set.GetFile() {
			for _, service := range file.GetService() {
				for _, m := range service.GetMethod() {
					if m.GetOptions().GetDeprecated() {
						deprecated = append(deprecated, m.GetName())
					}
				}
			}
		}
	})
	if !slices.Contains(deprecated, "MoveObject") {
		t.Fatalf("the schema deprecates %v, want MoveObject among them", deprecated)
	}

	// The host's dispatch names every one, and the libraries none.
	for _, output := range outputs {
		out, err := output.write(b)
		if err != nil {
			t.Fatal(err)
		}
		host := strings.HasSuffix(output.path, ".h")
		for _, name := range deprecated {
			if named := regexp.MustCompile(`["']` + name + `["']`).Match(out); named != host {
				t.Errorf("%s names %s: %t, want %t", output.path, name, named, host)
			}
		}
	}
}

// bindSchema compiles the repository's schema, applies change to it and
// resolves the bindings the writers take.
func bindSchema(t *testing.T, change func(*descriptorpb.FileDescriptorSet)) *bindings {
	t.Helper()
	t.Chdir("../..")
	set, err := compile(context.Background(), ".")
	if err != nil {
		t.Fatal(err)
	}
	change(set)
	s, err := readSchema(set, schemaFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.loadParts(partsFile); err != nil {
		t.Fatal(err)
	}
	b, err := s.bind()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// addField appends a string field named name to the message called message
// in set, numbered past its other fields.
func addField(t *testing.T, set *descriptorpb.FileDescriptorSet, message, name string) {
	t.Helper()
	for _, file := range set.GetFile() {
		for _, m := range file.GetMessageType() {
			if m.GetName() != message {
				continue
			}
			number := int32(1)
			for _, f := range m.GetField() {
				number = max(number, f.GetNumber()+1)
			}
			label := descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL
			kind := descriptorpb.FieldDescriptorProto_TYPE_STRING
			json := lowerCamel(name)
			m.Field = append(m.Field, &descriptorpb.FieldDescriptorProto{
				Name: &name, Number: &number, Label: &label, Type: &kind, JsonName: &json,
			})
			return
		}
	}
	t.Fatalf("no message %s in the schema", message)
}
