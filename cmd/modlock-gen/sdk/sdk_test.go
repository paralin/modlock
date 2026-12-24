package sdk

import (
	"bytes"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/aperturerobotics/protobuf-go-lite/types/descriptorpb"
	"github.com/paralin/modlock/cmd/modlock-gen/lang"
)

// load compiles the repository's schema after edit changes its descriptors.
func load(t *testing.T, edit func(*descriptorpb.FileDescriptorSet)) *Schema {
	// Compile from the repository root.
	t.Helper()
	t.Chdir("../../..")
	set, err := Compile(t.Context(), ".")
	if err != nil {
		t.Fatal(err)
	}
	if edit != nil {
		edit(set)
	}

	// Resolve the schema with the repository's parts.
	parts, err := os.ReadFile(partsFile)
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSchema(set, string(parts))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// TestGenerateMatchesRepository checks that the repository holds what the schema
// and the handwritten parts generate, so neither changes without the other.
func TestGenerateMatchesRepository(t *testing.T) {
	t.Chdir("../../..")
	files, err := Generate(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range files {
		got, err := os.ReadFile(name)
		if err != nil {
			t.Error(err)
		} else if !bytes.Equal(got, want) {
			t.Errorf("%s is stale; run go run ./cmd/modlock-gen sdk", name)
		}
	}
}

// TestSchema checks how calls, unions, classes and enums resolve.
func TestSchema(t *testing.T) {
	// Index the calls by name.
	s := load(t, nil)
	calls := map[string]*Call{}
	for _, c := range s.Calls {
		calls[c.Name] = c
	}

	// A method drops its class's noun, and a union response returns whole.
	move := calls["MoveObject"]
	if move == nil || move.Label != "move" || move.Class == nil || move.Class.Name != "WorldObject" {
		t.Errorf("MoveObject resolved to %+v", move)
	}
	if read := calls["ReadField"]; read == nil || read.ReturnsResponse() || !read.Result.IsUnion() {
		t.Errorf("ReadField resolved to %+v", read)
	}

	// The handwritten libraries make these calls themselves.
	if calls["Ui"] != nil || calls["Players"] != nil {
		t.Error("the libraries generate Ui or Players")
	}

	// Values lose their enum's prefix and the unset one is left out.
	i := slices.IndexFunc(s.Enums, func(e *Enum) bool { return e.Name == "CameraParam" })
	want := []string{"distance", "fieldOfView", "target", "verticalOffset", "horizontalOffset"}
	if got := s.Enums[i].Names(lang.LowerCamel); !slices.Equal(got, want) {
		t.Errorf("CameraParam has %v, want %v", got, want)
	}
}

// TestOutputConstructorsAbsorbNewFields adds a scalar to an output message, as a
// release that extends an event does, and checks each library a mod's test
// builds that event with. Readers keep the new field required, since the decoder
// always fills it, and the message's constructor takes every field as optional
// and fills the ones left out through the decoder, so a fixture built with it
// keeps compiling.
func TestOutputConstructorsAbsorbNewFields(t *testing.T) {
	s := load(t, func(set *descriptorpb.FileDescriptorSet) { addField(t, set, "PlayerControllers", "added_note") })
	for _, c := range []struct {
		write func(*Schema) ([]byte, error)
		want  []string
	}{
		{WriteTypeScript, []string{
			`(?s)export interface PlayerControllers \{[^}]*\n  readonly addedNote: string\n`,
			`(?s)function fromPlayerControllers\(.*?\n    addedNote: message\.addedNote \?\? '',\n`,
			`export const PlayerControllers = \{\n(?:  .*\n)*  of\(fields: Partial<PlayerControllers> = \{\}\): PlayerControllers \{\n    return \{ \.\.\.fromPlayerControllers\(\{\}\), \.\.\.fields \}\n`,
		}},
		{func(s *Schema) ([]byte, error) { return WritePython(s, "") }, []string{
			`(?s)class PlayerControllers:\n.*?\n    added_note: str = ""\n` +
				`.*?\n    def of\(cls, \*\*fields: Any\) -> Self:\n.*?\n        return dataclasses\.replace\(wire\.decode\(_SCHEMA, "PlayerControllers", b""\), \*\*fields\)\n`,
		}},
		{func(s *Schema) ([]byte, error) { return WriteLuau(s, "") }, []string{
			`export type PlayerControllers = \{\n(?:\t.*\n)*?\taddedNote: string,\n`,
			`(?s)modlock\.PlayerControllers = \{\n.*?\tof = function\(fields: \{\n(?:\t\t.*\n)*?\t\taddedNote: string\?,\n\t\}\?\): PlayerControllers\n` +
				`\t\tlocal value = wire\.decode\(schema, "PlayerControllers", ""\)\n`,
		}},
	} {
		out, err := c.write(s)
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

// TestParseParts checks that a parts file must assign each call to one part.
func TestParseParts(t *testing.T) {
	// Read parts whose calls follow the service's order.
	methods := []*Method{{Name: "Log"}, {Name: "Kill"}, {Name: "Chat"}}
	parts, err := parseParts("# comment\nplugin: Chat\n    Log\nheroes: Kill\n", methods)
	if err != nil {
		t.Fatal(err)
	}
	if len(parts) != 2 || parts[0].Interface() != "PluginCalls" || !slices.Equal(parts[0].Methods, []*Method{methods[0], methods[2]}) {
		t.Errorf("parsed %+v", parts)
	}

	// Refuse a partition with a hole, an overlap or an unknown name.
	for text, want := range map[string]string{
		"plugin: Log Kill":                    "Chat is in no part",
		"plugin: Log Kill Chat\nheroes: Kill": "Kill is already in part plugin",
		"plugin: Log Kill Chat Fly":           "Host has no call Fly",
		"plugin: Log\nplugin: Kill Chat":      "part plugin is listed twice",
		"  Log\nplugin: Kill Chat":            "needs a part above it",
		"Plugin: Log Kill Chat":               "want a part name",
	} {
		if _, err := parseParts(text, methods); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %s", text, err, want)
		}
	}
}

// addField appends a string field named name to the message called message in
// set, numbered past its other fields.
func addField(t *testing.T, set *descriptorpb.FileDescriptorSet, message, name string) {
	t.Helper()
	for _, file := range set.GetFile() {
		for _, m := range file.GetMessageType() {
			// Find the message.
			if m.GetName() != message {
				continue
			}

			// Number the field past the others.
			number := int32(1)
			for _, f := range m.GetField() {
				number = max(number, f.GetNumber()+1)
			}
			m.Field = append(m.Field, &descriptorpb.FieldDescriptorProto{
				Name: &name, Number: &number,
				Label: new(descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL),
				Type:  new(descriptorpb.FieldDescriptorProto_TYPE_STRING),
			})
			return
		}
	}
	t.Fatalf("no message %s in the schema", message)
}
