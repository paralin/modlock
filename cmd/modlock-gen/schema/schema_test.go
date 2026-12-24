package schema

import (
	"slices"
	"strings"
	"testing"

	"github.com/aperturerobotics/protobuf-go-lite/types/descriptorpb"
	"github.com/paralin/modlock/src/wasm/sdk"
)

// TestOptions checks that the options reach the model from the schema's source
// through the compiler in process, which drops options kept only in the source
// unless it is asked to keep them.
func TestOptions(t *testing.T) {
	// Load the repository's schema.
	s, err := Load(t.Context(), "../../..")
	if err != nil {
		t.Fatal(err)
	}

	// A method, a field and an enum value each carry one.
	calls := map[string]*Method{}
	for _, m := range s.Methods {
		calls[m.Name] = m
	}
	for name, want := range map[string]sdk.Call_Reach{
		"RemapInput": sdk.Call_SERVER, "SetTeamSeating": sdk.Call_MOD, "MoveObject": sdk.Call_WORLD,
		"Sound": sdk.Call_PLAYERS, "Pawns": sdk.Call_REACH_UNKNOWN,
	} {
		if got := calls[name].Call.GetReach(); got != want {
			t.Errorf("%s reaches %s, want %s", name, got, want)
		}
	}
	if !calls["Ui"].Call.GetByHand() || !calls["Chat"].Call.GetKeepsPawns() || calls["Log"].Call.GetGoName() != "logLine" {
		t.Error("a call lost an option")
	}
	if id := s.Rule(int32(sdk.Rule_RULE_NODE_ID)); id == nil || id.Shape.GetMax() != 64 || id.Shape.GetExtra() != "-.:" {
		t.Errorf("the node id rule is %+v", id)
	}
	if heroes := s.Tables["Heroes"]; len(heroes.Values) != 44 || heroes.Values[0].Token.GetHero().GetTitle() != "Abrams" {
		t.Errorf("the hero table holds %d heroes", len(heroes.Values))
	}
	if len(s.Reports) != 9 {
		t.Errorf("there are %d reports, want 9", len(s.Reports))
	}
}

// TestCheckRefuses checks that a schema whose options are missing or contradict
// its declarations does not resolve.
func TestCheckRefuses(t *testing.T) {
	// Compile once and edit a copy for each case.
	compiled, err := Compile(t.Context(), "../../..")
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		edit func(*descriptorpb.FileDescriptorSet)
		want string
	}{
		"a new call without options": {
			func(set *descriptorpb.FileDescriptorSet) { method(set, "Host", "Kill").Options = nil },
			"call Kill: needs a part",
		},
		"a call without a reach": {
			func(set *descriptorpb.FileDescriptorSet) {
				setCall(t, method(set, "Host", "Kill"), &sdk.Call{Part: sdk.Call_PART_HEROES})
			},
			"call Kill: changes something, so it needs a reach",
		},
		"a call that hides whom it names": {
			func(set *descriptorpb.FileDescriptorSet) {
				setCall(t, method(set, "Host", "Kill"), &sdk.Call{Part: sdk.Call_PART_HEROES, Reach: sdk.Call_WORLD})
			},
			"call Kill: names players, so its reach is not WORLD",
		},
		"a call that names nobody": {
			func(set *descriptorpb.FileDescriptorSet) {
				setCall(t, method(set, "Host", "Pause"), &sdk.Call{Part: sdk.Call_PART_MATCH, Reach: sdk.Call_PLAYERS})
			},
			"call Pause: reaches players, but its request has no player or players",
		},
		"an event without options": {
			func(set *descriptorpb.FileDescriptorSet) { method(set, "Mod", "Killed").Options = nil },
			"event Killed: needs the event option",
		},
		"a node's field nobody takes": {
			func(set *descriptorpb.FileDescriptorSet) { field(set, "Node", "tooltip").Options = nil },
			"field Node.tooltip: names no element that takes it",
		},
	} {
		t.Run(name, func(t *testing.T) {
			set := compiled.CloneVT()
			c.edit(set)
			if _, err := Resolve(set); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("got %v, want %s", err, c.want)
			}
		})
	}
}

// TestGaps checks that a gap leaves a name out of the library it is for, wherever
// the name is reached from, and that a line which does nothing is refused.
func TestGaps(t *testing.T) {
	// Leave a property of a record a style holds out of one library.
	s, err := Load(t.Context(), "../../..")
	if err != nil {
		t.Fatal(err)
	}
	gaps, err := ParseGaps("# why\n\npython Transition.curve\n", s.Interface)
	if err != nil {
		t.Fatal(err)
	}
	for language, want := range map[string]bool{"python": false, "luau": true} {
		style := s.Interface.In(language, gaps).Style
		i := slices.IndexFunc(style.Properties, func(p *Property) bool { return p.Name == "transition" })
		curve := slices.ContainsFunc(style.Properties[i].Record.Properties, func(p *Property) bool { return p.Name == "curve" })
		if curve != want {
			t.Errorf("%s has a transition's curve: %t, want %t", language, curve, want)
		}
	}

	// Refuse the lines that name nothing, or name it twice.
	for text, want := range map[string]string{
		"ruby Style.turn":                  "names no library",
		"python Style.spin":                "matches nothing",
		"luau Style.turn\nluau Style.turn": "is listed twice",
	} {
		if _, err := ParseGaps(text, s.Interface); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %s", text, err, want)
		}
	}
}

// method returns the method called name of the service called of in set.
func method(set *descriptorpb.FileDescriptorSet, of, name string) *descriptorpb.MethodDescriptorProto {
	for _, file := range set.GetFile() {
		for _, s := range file.GetService() {
			for _, m := range s.GetMethod() {
				if s.GetName() == of && m.GetName() == name {
					return m
				}
			}
		}
	}
	panic("no method " + of + "." + name)
}

// field returns the field called name of the message called of in set.
func field(set *descriptorpb.FileDescriptorSet, of, name string) *descriptorpb.FieldDescriptorProto {
	for _, file := range set.GetFile() {
		for _, m := range file.GetMessageType() {
			for _, f := range m.GetField() {
				if m.GetName() == of && f.GetName() == name {
					return f
				}
			}
		}
	}
	panic("no field " + of + "." + name)
}

// setCall gives m the call option call in place of its own.
func setCall(t *testing.T, m *descriptorpb.MethodDescriptorProto, call *sdk.Call) {
	// Encode the option as protoc does: a tag and a length before the message.
	t.Helper()
	data, err := call.MarshalVT()
	if err != nil {
		t.Fatal(err)
	}
	tagged := append([]byte{0xca, 0xf3, 0x18, byte(len(data))}, data...)
	m.Options = &descriptorpb.MethodOptions{}
	if err := m.Options.UnmarshalVT(tagged); err != nil {
		t.Fatal(err)
	}
}
