package persist

import (
	"math"
	"strings"
	"testing"

	persistpb "github.com/paralin/modlock/src/wasm/persist"
)

// setNumber sets a field to a number.
func setNumber(field string, n float64) *persistpb.Op {
	return &persistpb.Op{Field: field, Op: &persistpb.Op_Set{Set: &persistpb.Value{Value: &persistpb.Value_Number{Number: n}}}}
}

// maxOf keeps the higher of a field and n.
func maxOf(field string, n float64) *persistpb.Op {
	return &persistpb.Op{Field: field, Op: &persistpb.Op_Max{Max: n}}
}

// minOf keeps the lower of a field and n.
func minOf(field string, n float64) *persistpb.Op {
	return &persistpb.Op{Field: field, Op: &persistpb.Op_Min{Min: n}}
}

// remove takes a tag out of a field.
func remove(field, tag string) *persistpb.Op {
	return &persistpb.Op{Field: field, Op: &persistpb.Op_Remove{Remove: tag}}
}

// TestApplyBest keeps the lowest or highest number a field was given, its
// first one included, whichever side of zero it is on.
func TestApplyBest(t *testing.T) {
	for name, test := range map[string]struct {
		ops  []*persistpb.Op
		want float64
	}{
		"first min":    {[]*persistpb.Op{minOf("score", 9)}, 9},
		"lower min":    {[]*persistpb.Op{minOf("score", 9), minOf("score", 4)}, 4},
		"higher min":   {[]*persistpb.Op{minOf("score", 4), minOf("score", 9)}, 4},
		"first max":    {[]*persistpb.Op{maxOf("score", -9)}, -9},
		"higher max":   {[]*persistpb.Op{maxOf("score", -9), maxOf("score", -4)}, -4},
		"min of a set": {[]*persistpb.Op{setNumber("score", 5), minOf("score", 7)}, 5},
		"set again":    {[]*persistpb.Op{maxOf("score", 50), setNumber("score", 1)}, 1},
	} {
		next, _, err := Apply(stats, nil, test.ops, "")
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got := next.GetRecord().GetFields()["score"].GetNumber(); got != test.want {
			t.Errorf("%s keeps %v, want %v", name, got, test.want)
		}
	}
}

// TestApplyTags keeps tags in order and once each, removes them, and leaves
// the stored record as it was.
func TestApplyTags(t *testing.T) {
	// Store three tags, one given twice.
	stored, _, err := Apply(stats, nil, []*persistpb.Op{insert("unlocks", "cone"), insert("unlocks", "box"), insert("unlocks", "tree"), insert("unlocks", "box")}, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(stored.GetRecord().GetFields()["unlocks"].GetTags().GetMembers(), " "); got != "box cone tree" {
		t.Fatalf("stored %q, want box cone tree", got)
	}

	// Remove one, and one the record does not hold.
	before := stored.CloneVT()
	next, _, err := Apply(stats, stored, []*persistpb.Op{remove("unlocks", "cone"), remove("unlocks", "lamp")}, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(next.GetRecord().GetFields()["unlocks"].GetTags().GetMembers(), " "); got != "box tree" {
		t.Errorf("left %q, want box tree", got)
	}
	if !stored.EqualVT(before) {
		t.Errorf("the stored record changed from %v to %v", before, stored)
	}

	// Removing from a record never written leaves no tags.
	empty, _, err := Apply(stats, nil, []*persistpb.Op{remove("unlocks", "cone")}, "")
	if err != nil || len(empty.GetRecord().GetFields()["unlocks"].GetTags().GetMembers()) != 0 {
		t.Errorf("got %v, %v; want no tags", empty, err)
	}
}

// TestApplyRefusesOp names the field, its kind and the operation of a change
// the field does not take, and changes nothing.
func TestApplyRefusesOp(t *testing.T) {
	for want, op := range map[string]*persistpb.Op{
		"roundsWon, a KIND_COUNT, cannot take max":   maxOf("roundsWon", 1),
		"roundsWon, a KIND_COUNT, cannot take min":   minOf("roundsWon", 1),
		"bestHide, a KIND_MAX, cannot take min":      minOf("bestHide", 1),
		"bestHide, a KIND_MAX, cannot take add":      add("bestHide", 1),
		"bestHide, a KIND_MAX, cannot take this set": setNumber("bestHide", 1),
		"title, a KIND_STRING, cannot take insert":   insert("title", "a"),
		"title, a KIND_STRING, cannot take remove":   remove("title", "a"),
		"title, a KIND_STRING, cannot take this set": setNumber("title", 1),
		"unlocks, a KIND_TAGS, cannot take this set": setText("unlocks", "a"),
		"score, a KIND_NUMBER, cannot take an empty": {Field: "score", Op: &persistpb.Op_Set{Set: &persistpb.Value{}}},
		"score: the change names no operation":       {Field: "score"},
		"score takes a finite number":                setNumber("score", math.NaN()),
		"bestHide takes a finite number":             maxOf("bestHide", math.Inf(1)),
		"roundsWon counts whole numbers":             setNumber("roundsWon", 1.5),
		"roundsWon adds whole numbers":               add("roundsWon", -1),
		"title holds up to 8 bytes":                  setText("title", "too long!"),
		"unlocks takes tags of 1 to 32 bytes":        insert("unlocks", ""),
		`stats declares no field "luck"`:             add("luck", 1),
	} {
		next, repeated, err := Apply(stats, nil, []*persistpb.Op{setNumber("score", 1), op}, "key")
		refused(t, err, want)
		if next != nil || repeated {
			t.Errorf("%s: got %v, repeated %v", want, next, repeated)
		}
	}
}

// TestApplySumOverflow refuses an add whose sum is no longer finite.
func TestApplySumOverflow(t *testing.T) {
	_, _, err := Apply(stats, nil, []*persistpb.Op{add("score", math.MaxFloat64), add("score", math.MaxFloat64)}, "key")
	refused(t, err, "score takes a finite number")
}

// TestApplyUnknownKind names the number of a kind this build does not know.
func TestApplyUnknownKind(t *testing.T) {
	future := &persistpb.RecordType{Name: "stats", Fields: map[string]*persistpb.Field{"score": {Kind: 99}}}
	_, _, err := Apply(future, nil, []*persistpb.Op{setNumber("score", 1)}, "")
	refused(t, err, "score, a 99, cannot take this set")
}
