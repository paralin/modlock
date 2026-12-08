// Package persist holds the rules for the records a mod keeps for each
// player through the host's persist service: which record types a manifest
// may declare, and how an update's field operations change a record. A host
// that serves the service applies updates with Apply, so every host agrees
// on what an update does and what it refuses.
package persist

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"

	"github.com/paralin/modlock/src/wasm"
	persistpb "github.com/paralin/modlock/src/wasm/persist"
	"github.com/pkg/errors"
)

// Service is the name mods call the persist service by.
const Service = "persist"

const (
	// TypeLimit bounds the record types one mod declares.
	TypeLimit = 8
	// FieldLimit bounds the fields of one record type.
	FieldLimit = 32
	// RecordBytes bounds one record's encoded values.
	RecordBytes = 8 << 10
	// OpLimit bounds the operations of one update.
	OpLimit = 32
	// ManyLimit bounds the players one GetMany reads.
	ManyLimit = 16
	// RecentKeys is how many update keys a record remembers.
	RecentKeys = 64
	// UpdateKeyBytes bounds one update key.
	UpdateKeyBytes = 64
	// TagLimit bounds the members of one tags field.
	TagLimit = 256
	// TagBytes bounds one tag.
	TagBytes = 32
	// StringBytes is a string field's bound when it declares none.
	StringBytes = 64
	// StringLimit bounds what a string field may declare.
	StringLimit = 256
)

// namePattern matches a record type or field name.
var namePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,31}$`)

// Shorter names for the field kinds the rules below switch on.
const (
	kindCount  = persistpb.Field_KIND_COUNT
	kindNumber = persistpb.Field_KIND_NUMBER
	kindMax    = persistpb.Field_KIND_MAX
	kindString = persistpb.Field_KIND_STRING
	kindTags   = persistpb.Field_KIND_TAGS
)

// Refusal is the error of a call a host refuses: the call broke a rule of
// its record type or a bound, and the record is unchanged. Its text tells
// the mod's author which.
type Refusal string

// Error returns the refusal's text.
func (r Refusal) Error() string { return string(r) }

// refuse returns a Refusal of the formatted text.
func refuse(format string, args ...any) error {
	return Refusal(fmt.Sprintf(format, args...))
}

// Find returns the record type named name that manifest declares, or nil.
func Find(manifest *wasm.Manifest, name string) *persistpb.RecordType {
	for _, recordType := range manifest.GetPersist() {
		if recordType.GetName() == name {
			return recordType
		}
	}
	return nil
}

// Validate checks the record types manifest declares, and that it names the
// persist service exactly when it declares record types.
func Validate(manifest *wasm.Manifest) error {
	// Check the service and the types go together.
	types := manifest.GetPersist()
	named := slices.ContainsFunc(manifest.GetServices(), func(s *wasm.Service) bool { return s.GetName() == Service })
	switch {
	case named && len(types) == 0:
		return errors.New("mod.json names the persist service but declares no persist record types")
	case !named && len(types) != 0:
		return errors.New(`mod.json declares persist record types, so it also names {"name": "persist"} in services`)
	case len(types) > TypeLimit:
		return errors.Errorf("mod.json declares more than %d persist record types", TypeLimit)
	}

	// Check each type, and that no name is declared twice.
	seen := make(map[string]bool, len(types))
	for _, recordType := range types {
		if err := validate(recordType); err != nil {
			return err
		}
		name := recordType.GetName()
		if seen[name] {
			return errors.Errorf("mod.json declares persist record type %q twice", name)
		}
		seen[name] = true
	}
	return nil
}

// validate checks one declared record type.
func validate(recordType *persistpb.RecordType) error {
	// Check the name and the writers.
	name := recordType.GetName()
	if !namePattern.MatchString(name) {
		return errors.Errorf("persist record type %q name must be up to 32 letters, digits and underscores, starting with a letter", name)
	}
	switch recordType.GetWriters() {
	case persistpb.Writers_WRITERS_SERVERS, persistpb.Writers_WRITERS_PLAYERS:
	default:
		return errors.Errorf("persist record type %q writers must be WRITERS_SERVERS or WRITERS_PLAYERS", name)
	}

	// Check each field.
	fields := recordType.GetFields()
	if len(fields) == 0 || len(fields) > FieldLimit {
		return errors.Errorf("persist record type %q declares 1 to %d fields", name, FieldLimit)
	}
	for field, declared := range fields {
		if !namePattern.MatchString(field) {
			return errors.Errorf("persist record type %q field %q name must be up to 32 letters, digits and underscores, starting with a letter", name, field)
		}
		kind := declared.GetKind()
		if _, ok := persistpb.Field_Kind_name[int32(kind)]; !ok || kind == persistpb.Field_KIND_UNKNOWN {
			return errors.Errorf("persist record type %q field %q kind must be KIND_COUNT, KIND_NUMBER, KIND_MAX, KIND_STRING or KIND_TAGS", name, field)
		}
		if maxBytes := declared.GetMaxBytes(); maxBytes != 0 && (kind != kindString || maxBytes > StringLimit) {
			return errors.Errorf("persist record type %q field %q maxBytes is for a KIND_STRING field, up to %d", name, field, StringLimit)
		}
	}
	return nil
}

// CheckKey refuses a record key: each player has one record of each type
// until hosts set a bound for keyed records.
func CheckKey(key string) error {
	if key != "" {
		return refuse("persist records take no key yet; leave key empty")
	}
	return nil
}

// Apply returns stored, a record of recordType as a host keeps it or nil for
// one never written, changed by ops. An update whose key is among the
// record's recent keys is left out, and Apply reports it repeated with the
// record unchanged. It refuses the whole update, changing nothing, when an op
// breaks its field's rules or the result passes a bound. stored is not
// modified.
func Apply(recordType *persistpb.RecordType, stored *persistpb.StoredRecord, ops []*persistpb.Op, updateKey string) (*persistpb.StoredRecord, bool, error) {
	// Check the update's bounds and its key.
	if len(ops) == 0 || len(ops) > OpLimit {
		return nil, false, refuse("a persist update makes 1 to %d changes", OpLimit)
	}
	if len(updateKey) > UpdateKeyBytes {
		return nil, false, refuse("a persist update key is up to %d bytes", UpdateKeyBytes)
	}
	if updateKey == "" && hasAdd(ops) {
		return nil, false, refuse("a persist update that adds needs an update key, so a resend counts once")
	}

	// A repeated key returns the stored record without applying its ops.
	next := stored.CloneVT()
	if next == nil {
		next = &persistpb.StoredRecord{}
	}
	if updateKey != "" && slices.Contains(next.GetRecentKeys(), updateKey) {
		return next, true, nil
	}
	if next.Record == nil {
		next.Record = &persistpb.Record{}
	}
	if next.Record.Fields == nil {
		next.Record.Fields = map[string]*persistpb.Value{}
	}
	if next.Kinds == nil {
		next.Kinds = map[string]persistpb.Field_Kind{}
	}

	// Apply each op to its field.
	for _, op := range ops {
		field := op.GetField()
		declared := recordType.GetFields()[field]
		if declared == nil {
			return nil, false, refuse("persist record type %s declares no field %q", recordType.GetName(), field)
		}
		value, err := applyOp(declared, next.Kinds[field], next.Record.Fields[field], op)
		if err != nil {
			return nil, false, err
		}
		next.Record.Fields[field] = value
		next.Kinds[field] = declared.GetKind()
	}

	// Check the result's size, and remember the key among the latest ones.
	if size := next.Record.SizeVT(); size > RecordBytes {
		return nil, false, refuse("a persist record is up to %d bytes; this update makes it %d", RecordBytes, size)
	}
	if updateKey != "" {
		next.RecentKeys = append(next.RecentKeys, updateKey)
		if extra := len(next.RecentKeys) - RecentKeys; extra > 0 {
			next.RecentKeys = slices.Delete(next.RecentKeys, 0, extra)
		}
	}
	next.Version++
	return next, false, nil
}

// hasAdd reports whether any of ops adds to a field. Every other op leaves
// the same record when applied twice.
func hasAdd(ops []*persistpb.Op) bool {
	return slices.ContainsFunc(ops, func(op *persistpb.Op) bool {
		_, ok := op.GetOp().(*persistpb.Op_Add)
		return ok
	})
}

// holds reports whether value, as stored by a field of kind wrote, may be
// changed by a field of kind: only when the kinds are the same, so a best
// score kept by a max is never added to by a count. A value with no recorded
// kind is held by no field.
func holds(kind, wrote persistpb.Field_Kind, value *persistpb.Value) bool {
	if wrote != kind {
		return false
	}
	switch value.GetValue().(type) {
	case *persistpb.Value_Number:
		return kind == kindCount || kind == kindNumber || kind == kindMax
	case *persistpb.Value_Text:
		return kind == kindString
	case *persistpb.Value_Tags:
		return kind == kindTags
	}
	return false
}

// isWhole reports whether v is a whole number from zero up, as a count holds.
func isWhole(v float64) bool {
	return v >= 0 && v == math.Trunc(v)
}

// tagsValue wraps members as a tags value.
func tagsValue(members []string) *persistpb.Value {
	return &persistpb.Value{Value: &persistpb.Value_Tags{Tags: &persistpb.Tags{Members: members}}}
}

// applyOp returns value, a field's current value or nil, changed by op. wrote
// is the kind of the field that stored value. It refuses an op on a value of
// another kind than the field's, such as a best score an earlier build kept
// with a max in a field this build counts, rather than read the value as the
// new kind.
func applyOp(field *persistpb.Field, wrote persistpb.Field_Kind, value *persistpb.Value, op *persistpb.Op) (*persistpb.Value, error) {
	// Keep the earlier value's declared kind before choosing an operation.
	name, kind := op.GetField(), field.GetKind()
	isSet := value.GetValue() != nil
	if isSet && !holds(kind, wrote, value) {
		return nil, refuse("persist field %s holds a value of another kind than this release's %s, kept by an earlier release; the record is unchanged",
			name, kindName(kind))
	}

	// number checks a new numeric value against the field's kind.
	number := func(v float64) (*persistpb.Value, error) {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, refuse("persist field %s takes a finite number", name)
		}
		if kind == kindCount && !isWhole(v) {
			return nil, refuse("persist field %s counts whole numbers from zero up", name)
		}
		return &persistpb.Value{Value: &persistpb.Value_Number{Number: v}}, nil
	}

	// keepBest returns candidate when the field is unset or it beats the
	// current value, and the current value otherwise.
	keepBest := func(candidate float64, beats bool) (*persistpb.Value, error) {
		if !isSet || beats {
			return number(candidate)
		}
		return value, nil
	}

	// Apply the operation the field's kind allows to the current number.
	current := value.GetNumber()
	switch o := op.GetOp().(type) {
	case *persistpb.Op_Add:
		if kind == kindCount || kind == kindNumber {
			if kind == kindCount && !isWhole(o.Add) {
				return nil, refuse("persist field %s adds whole numbers from zero up", name)
			}
			return number(current + o.Add)
		}
	case *persistpb.Op_Max:
		if kind == kindNumber || kind == kindMax {
			return keepBest(o.Max, o.Max > current)
		}
	case *persistpb.Op_Min:
		if kind == kindNumber {
			return keepBest(o.Min, o.Min < current)
		}
	case *persistpb.Op_Set:
		switch set := o.Set.GetValue().(type) {
		case *persistpb.Value_Number:
			if kind == kindCount || kind == kindNumber {
				return number(set.Number)
			}
		case *persistpb.Value_Text:
			if kind == kindString {
				limit := int(field.GetMaxBytes())
				if limit == 0 {
					limit = StringBytes
				}
				if len(set.Text) > limit {
					return nil, refuse("persist field %s holds up to %d bytes", name, limit)
				}
				return &persistpb.Value{Value: &persistpb.Value_Text{Text: set.Text}}, nil
			}
		}
	case *persistpb.Op_Insert:
		if kind == kindTags {
			if len(o.Insert) == 0 || len(o.Insert) > TagBytes {
				return nil, refuse("persist field %s takes tags of 1 to %d bytes", name, TagBytes)
			}
			members := value.GetTags().GetMembers()
			at, found := slices.BinarySearch(members, o.Insert)
			if found {
				return tagsValue(slices.Clone(members)), nil
			}
			if len(members) >= TagLimit {
				return nil, refuse("persist field %s holds up to %d tags", name, TagLimit)
			}
			// slices.Insert on a clipped slice reallocates, leaving the stored members as they were.
			return tagsValue(slices.Insert(slices.Clip(members), at, o.Insert)), nil
		}
	case *persistpb.Op_Remove:
		if kind == kindTags {
			members := slices.Clone(value.GetTags().GetMembers())
			if at, found := slices.BinarySearch(members, o.Remove); found {
				members = slices.Delete(members, at, at+1)
			}
			return tagsValue(members), nil
		}
	default:
		return nil, refuse("persist field %s: the change names no operation", name)
	}
	return nil, refuse("persist field %s, a %s, cannot take %s", name, kindName(kind), opName(op))
}

// kindName is a field kind as mod.json writes it.
func kindName(kind persistpb.Field_Kind) string {
	if name, ok := persistpb.Field_Kind_name[int32(kind)]; ok {
		return name
	}
	return strconv.Itoa(int(kind))
}

// opName is the name of op's operation.
func opName(op *persistpb.Op) string {
	switch op.GetOp().(type) {
	case *persistpb.Op_Add:
		return "add"
	case *persistpb.Op_Max:
		return "max"
	case *persistpb.Op_Min:
		return "min"
	case *persistpb.Op_Set:
		if op.GetSet().GetValue() == nil {
			return "an empty set"
		}
		return "this set"
	case *persistpb.Op_Insert:
		return "insert"
	case *persistpb.Op_Remove:
		return "remove"
	}
	return "this change"
}
