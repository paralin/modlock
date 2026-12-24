package emit

import (
	"bytes"
	"os"
	"regexp"
	"slices"
	"testing"

	"github.com/aperturerobotics/protobuf-go-lite/types/descriptorpb"
	"github.com/paralin/modlock/cmd/modlock-gen/lang"
	"github.com/paralin/modlock/cmd/modlock-gen/schema"
)

// load compiles the repository's schema after edit changes its descriptors.
func load(t *testing.T, edit func(*descriptorpb.FileDescriptorSet)) *schema.Schema {
	// Compile from the repository root.
	t.Helper()
	t.Chdir("../../..")
	set, err := schema.Compile(t.Context(), ".")
	if err != nil {
		t.Fatal(err)
	}
	if edit != nil {
		edit(set)
	}
	s, err := schema.Resolve(set)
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
	calls := map[string]*schema.Call{}
	for _, c := range s.Calls {
		calls[c.Name] = c
	}

	// A method drops its class's noun, deprecated methods stay out of the
	// libraries, and a union response returns whole.
	move := calls["MoveEntity"]
	if move == nil || move.Label != "move" || move.Class == nil || move.Class.Name != "Entity" {
		t.Errorf("MoveEntity resolved to %+v", move)
	}
	if calls["MoveObject"] != nil {
		t.Error("MoveObject is deprecated and must not be generated for libraries")
	}
	if create := calls["CreateEntity"]; create == nil || create.Result == nil || create.Result.Class == nil || create.Result.Class.Name != "Entity" {
		t.Errorf("CreateEntity resolved to %+v", create)
	}
	if read := calls["ReadField"]; read == nil || read.ReturnsResponse() || !read.Result.IsUnion() {
		t.Errorf("ReadField resolved to %+v", read)
	}

	// The handwritten libraries make these calls themselves.
	if calls["Ui"] != nil || calls["Players"] != nil {
		t.Error("the libraries generate Ui or Players")
	}

	// Values lose their enum's prefix and the unset one is left out.
	i := slices.IndexFunc(s.Enums, func(e *schema.Enum) bool { return e.Name == "CameraParam" })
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
		write func(*schema.Schema) ([]byte, error)
		want  []string
	}{
		{WriteTypeScript, []string{
			`(?s)export interface PlayerControllers \{[^}]*\n  readonly addedNote: string\n`,
			`(?s)function fromPlayerControllers\(.*?\n    addedNote: message\.addedNote \?\? '',\n`,
			`export const PlayerControllers = \{\n(?:  .*\n)*  of\(fields: Partial<PlayerControllers> = \{\}\): PlayerControllers \{\n    return \{ \.\.\.fromPlayerControllers\(\{\}\), \.\.\.fields \}\n`,
		}},
		{func(s *schema.Schema) ([]byte, error) { return WritePython(s, "") }, []string{
			`(?s)class PlayerControllers:\n.*?\n    added_note: str = ""\n` +
				`.*?\n    def of\(cls, \*\*fields: Any\) -> Self:\n.*?\n        return dataclasses\.replace\(wire\.decode\(_SCHEMA, "PlayerControllers", b""\), \*\*fields\)\n`,
		}},
		{func(s *schema.Schema) ([]byte, error) { return WriteLuau(s, "") }, []string{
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

// TestInterfaceAbsorbsNewProperties adds a property to the style, and checks that
// each library takes it, encodes it and gets a case that checks the encoding,
// with only the schema changed.
func TestInterfaceAbsorbsNewProperties(t *testing.T) {
	// Generate every file with the new property.
	s := load(t, func(set *descriptorpb.FileDescriptorSet) { addField(t, set, "Style", "added_note") })
	gaps, err := os.ReadFile("cmd/modlock-gen/gaps.txt")
	if err != nil {
		t.Fatal(err)
	}
	if s.Gaps, err = schema.ParseGaps(string(gaps), s.Interface); err != nil {
		t.Fatal(err)
	}
	files, err := generate(s)
	if err != nil {
		t.Fatal(err)
	}

	// Find the property in each.
	for name, want := range map[string]string{
		"js/src/ui/types.gen.ts":           "addedNote?: string",
		"js/src/ui/encode.gen.ts":          "addedNote: style.addedNote",
		"js/test/conformance.gen.ts":       `style: { addedNote: "a" }`,
		"mod/ui/elements.gen.go":           ".AddedNote",
		"mod/ui/conformance.gen_test.go":   `Style{AddedNote: "a"}`,
		"luau/modlock/ui.luau":             "addedNote = value.addedNote",
		"luau/test/conformance.luau":       `style = { addedNote = "a" }`,
		"python/modlock/ui.py":             `"added_note": value.get("added_note")`,
		"python/test/conformance_cases.py": `style={"added_note": "a"}`,
	} {
		if !bytes.Contains(files[name], []byte(want)) {
			t.Errorf("%s lacks %s", name, want)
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
