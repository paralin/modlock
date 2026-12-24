package persist

import (
	"math"
	"slices"
	"strconv"

	persistpb "github.com/paralin/modlock/src/wasm/persist"
)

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

	// Apply each op to its field.
	makeMaps(next)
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

// makeMaps gives record the maps an update writes to.
func makeMaps(record *persistpb.StoredRecord) {
	if record.Record == nil {
		record.Record = &persistpb.Record{}
	}
	if record.Record.Fields == nil {
		record.Record.Fields = map[string]*persistpb.Value{}
	}
	if record.Kinds == nil {
		record.Kinds = map[string]persistpb.Field_Kind{}
	}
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
	if value.GetValue() != nil && !holds(kind, wrote, value) {
		return nil, refuse("persist field %s holds a value of another kind than this release's %s, kept by an earlier release; the record is unchanged",
			name, kindName(kind))
	}

	// Apply the operation when the field's kind allows it.
	c := &change{field: field, name: name, value: value}
	numeric := kind == kindCount || kind == kindNumber
	switch o := op.GetOp().(type) {
	case *persistpb.Op_Add:
		if numeric {
			return c.add(o.Add)
		}
	case *persistpb.Op_Max:
		if kind == kindNumber || kind == kindMax {
			return c.keepBest(o.Max, o.Max > value.GetNumber())
		}
	case *persistpb.Op_Min:
		if kind == kindNumber {
			return c.keepBest(o.Min, o.Min < value.GetNumber())
		}
	case *persistpb.Op_Set:
		switch set := o.Set.GetValue().(type) {
		case *persistpb.Value_Number:
			if numeric {
				return c.number(set.Number)
			}
		case *persistpb.Value_Text:
			if kind == kindString {
				return c.text(set.Text)
			}
		}
	case *persistpb.Op_Insert:
		if kind == kindTags {
			return c.insert(o.Insert)
		}
	case *persistpb.Op_Remove:
		if kind == kindTags {
			return c.remove(o.Remove), nil
		}
	default:
		return nil, refuse("persist field %s: the change names no operation", name)
	}
	return nil, refuse("persist field %s, a %s, cannot take %s", name, kindName(kind), opName(op))
}

// change is one operation on one field. Its methods return the field's new
// value and leave the current one as it is.
type change struct {
	// field declares the field.
	field *persistpb.Field
	// name is the field's name.
	name string
	// value is the current value, or nil.
	value *persistpb.Value
}

// number returns v once it fits a field of numbers.
func (c *change) number(v float64) (*persistpb.Value, error) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return nil, refuse("persist field %s takes a finite number", c.name)
	}
	if c.field.GetKind() == kindCount && !isWhole(v) {
		return nil, refuse("persist field %s counts whole numbers from zero up", c.name)
	}
	return &persistpb.Value{Value: &persistpb.Value_Number{Number: v}}, nil
}

// add returns the current number plus v.
func (c *change) add(v float64) (*persistpb.Value, error) {
	if c.field.GetKind() == kindCount && !isWhole(v) {
		return nil, refuse("persist field %s adds whole numbers from zero up", c.name)
	}
	return c.number(c.value.GetNumber() + v)
}

// keepBest returns candidate when the field is unset or it beats the current
// value, and the current value otherwise.
func (c *change) keepBest(candidate float64, beats bool) (*persistpb.Value, error) {
	if c.value.GetValue() == nil || beats {
		return c.number(candidate)
	}
	return c.value, nil
}

// text returns text once it fits the field's bound.
func (c *change) text(text string) (*persistpb.Value, error) {
	limit := int(c.field.GetMaxBytes())
	if limit == 0 {
		limit = StringBytes
	}
	if len(text) > limit {
		return nil, refuse("persist field %s holds up to %d bytes", c.name, limit)
	}
	return &persistpb.Value{Value: &persistpb.Value_Text{Text: text}}, nil
}

// insert returns the current tags with tag among them, in order.
func (c *change) insert(tag string) (*persistpb.Value, error) {
	// Find the tag's place.
	if tag == "" || len(tag) > TagBytes {
		return nil, refuse("persist field %s takes tags of 1 to %d bytes", c.name, TagBytes)
	}
	members := c.value.GetTags().GetMembers()
	at, found := slices.BinarySearch(members, tag)
	if found {
		return tagsValue(slices.Clone(members)), nil
	}
	if len(members) >= TagLimit {
		return nil, refuse("persist field %s holds up to %d tags", c.name, TagLimit)
	}

	// Inserting into a clipped slice reallocates, which leaves the stored
	// members as they were.
	return tagsValue(slices.Insert(slices.Clip(members), at, tag)), nil
}

// remove returns the current tags without tag.
func (c *change) remove(tag string) *persistpb.Value {
	members := slices.Clone(c.value.GetTags().GetMembers())
	if at, found := slices.BinarySearch(members, tag); found {
		members = slices.Delete(members, at, at+1)
	}
	return tagsValue(members)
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
