package persist

import (
	"cmp"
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

	// Make the maps of a record never written.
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
		// Find the field the op names.
		field := op.GetField()
		declared := recordType.GetFields()[field]
		if declared == nil {
			return nil, false, refuse("persist record type %s declares no field %q", recordType.GetName(), field)
		}

		// Keep the changed value with the kind that wrote it.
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
				limit := int(cmp.Or(field.GetMaxBytes(), StringBytes))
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
			members := slices.Clone(value.GetTags().GetMembers())
			at, found := slices.BinarySearch(members, o.Insert)
			if found {
				return tagsValue(members), nil
			}
			if len(members) >= TagLimit {
				return nil, refuse("persist field %s holds up to %d tags", name, TagLimit)
			}
			return tagsValue(slices.Insert(members, at, o.Insert)), nil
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
