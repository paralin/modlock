package emit

import (
	"slices"
	"strings"

	"github.com/paralin/modlock/cmd/modlock-gen/lang"
	"github.com/paralin/modlock/cmd/modlock-gen/schema"
	"github.com/pkg/errors"
)

// referenceNames are the types the reference describes, in page order.
var referenceNames = strings.Fields(`Vector Angles Lane Pawn PlayerScore BotOptions Ability AbilityOptions
	CameraOptions CameraParam SoundOptions CueRule Entity WorldObject TextOptions TextAlign TextVerticalAlign
	ModelOptions ParticleOptions ParticlePoint ParticleAnchor FogOptions PrecacheOptions EntityClassName
	FieldType FieldValue`)

// referenceNotes are the sentences that open a type's entry.
var referenceNotes = map[string]string{
	"Vector":      "Positions use game units.",
	"Angles":      "Pitch, yaw and roll are in degrees.",
	"Entity":      "[The world](/guides/world#entities) lists its methods.",
	"WorldObject": "A `WorldObject` is an [Entity](#entity). This older name of its handle is deprecated.",
}

// referenceEntry is one type of the reference.
type referenceEntry struct {
	// Name is the type's name.
	Name string
	// Anchor is the entry's link target.
	Anchor string
	// Note opens the entry, or is empty.
	Note string
	// Languages are its declarations in each language.
	Languages []referenceLanguage
}

// referenceLanguage is one type in one language.
type referenceLanguage struct {
	// Name is the language's name on the page, such as ts.
	Name string
	// Lines are the type's fields or values.
	Lines []string
}

// WriteReference returns docs/content/reference/sdk-types.mdx, the fields and
// values of the types mods use most, as each library declares them.
func WriteReference(s *schema.Schema) ([]byte, error) {
	entries := make([]referenceEntry, len(referenceNames))
	for i, name := range referenceNames {
		languages := reference(s, name)
		if languages == nil {
			return nil, errors.Errorf("the schema has no public type %s", name)
		}
		entries[i] = referenceEntry{Name: name, Anchor: strings.ToLower(name), Note: referenceNotes[name], Languages: languages}
	}
	return render("sdk-types.mdx.tmpl", nil, entries)
}

// reference returns the declarations of the type s names name in each language, or
// nil when it has none.
func reference(s *schema.Schema, name string) []referenceLanguage {
	// A class shows its key, or its deprecated alias when it extends a parent.
	if i := slices.IndexFunc(s.Classes, func(c *schema.Class) bool { return c.Name == name }); i >= 0 {
		c := s.Classes[i]
		key, goKey, goType := c.Key, c.GoKey, c.GoType
		if c.Parent != nil && c.Alias != "" {
			key, goKey, goType = c.Alias, c.GoAlias, c.Keyed().GoType
		}
		return referenceLanguages([]string{"readonly " + key + ": number"}, []string{key + ": number"},
			[]string{key + ": int"}, []string{goKey + " " + goType})
	}

	// An enum shows its values.
	if i := slices.IndexFunc(s.Enums, func(e *schema.Enum) bool { return e.Name == name && e.Public() }); i >= 0 {
		e := s.Enums[i]
		camel := e.Names(lang.LowerCamel)
		return referenceLanguages(lang.Quote("'", camel), lang.Quote(`"`, camel), lang.Quote(`"`, e.Names(keep)),
			e.Names(func(short string) string { return e.Name + lang.Camel(short) }))
	}

	// A union shows its cases' types.
	i := slices.IndexFunc(s.Messages, func(m *schema.Message) bool { return m.Public() && (m.Name == name || m.Mapped() == name) })
	if i < 0 {
		return nil
	}
	m := s.Messages[i]
	ts, lu, py := newTypeScript(), newLuau(""), newPython(s, "")
	if m.IsBareUnion() {
		o := m.Union()
		return referenceLanguages([]string{ts.union(o)}, []string{lu.union(o)}, []string{py.union(o)}, []string{"any"})
	}

	// A message shows its fields.
	return referenceLanguages(memberLines(m.Members(), ts.member), memberLines(m.Members(), lu.member),
		memberLines(pythonMembers(m), py.member), memberLines(m.Members(), goMember))
}

// referenceLanguages names the lines of each language in page order.
func referenceLanguages(ts, luau, python, golang []string) []referenceLanguage {
	return []referenceLanguage{{"ts", ts}, {"luau", luau}, {"python", python}, {"go", golang}}
}

// memberLines returns the declaration of each of members.
func memberLines(members []*schema.Member, declare func(*schema.Member) string) []string {
	lines := make([]string, len(members))
	for i, m := range members {
		lines[i] = declare(m)
	}
	return lines
}

// goMember returns one field of the Go struct of a message, whose oneof takes
// the wrapper of any of its cases. The struct holds a class as its number and a
// union as its message.
func goMember(m *schema.Member) string {
	// List a oneof's wrappers.
	name := lang.Camel(m.Name()) + " "
	if m.Oneof != nil {
		wrappers := make([]string, len(m.Oneof.Fields))
		for i, f := range m.Oneof.Fields {
			wrappers[i] = "*" + m.Message.Name + lang.Camel(f.Name)
		}
		return name + strings.Join(wrappers, " | ")
	}

	// Spell the struct's own type.
	raw := *m.Field
	raw.Class = nil
	if raw.IsUnion() {
		element := "*" + raw.Message.Name
		if raw.Repeated {
			element = "[]" + element
		}
		return name + element
	}
	return name + goType(&raw)
}
