package devtools

import (
	"slices"
	"strings"
	"testing"

	"github.com/paralin/modlock/source2/vconsole"
)

// TestRemarks formats each kind of problem a console command run can report.
func TestRemarks(t *testing.T) {
	// Check done, unknown commands, mismatches, cut output and timeouts.
	done := vconsole.Output{Completed: true}
	for name, test := range map[string]struct {
		ran  vconsole.Result
		want []string
	}{
		"done":     {vconsole.Result{Output: done}, nil},
		"unknown":  {vconsole.Result{Output: done, Unknown: []string{"a", "b"}}, []string{"no command a, b"}},
		"mismatch": {vconsole.Result{Output: done, Mismatches: []vconsole.Mismatch{{Name: "sv_gravity", Asked: "x", Value: "800"}}}, []string{`sv_gravity holds "800", not "x"`}},
		"cut":      {vconsole.Result{Output: vconsole.Output{Completed: true, Cut: true}}, []string{"still went on"}},
		"timeout":  {vconsole.Result{Output: vconsole.Output{Cut: true}, Unknown: []string{"a"}}, []string{"no command a", "did not finish"}},
	} {
		got := remarks(&test.ran)
		if len(got) != len(test.want) {
			t.Errorf("%s: got %q, want %q", name, got, test.want)
			continue
		}
		for i, want := range test.want {
			if !strings.Contains(got[i], want) {
				t.Errorf("%s: got %q, want %q", name, got[i], want)
			}
		}
	}
}

// TestSearch lists the entries named so before those whose help says so, each
// by name, and counts what it leaves out.
func TestSearch(t *testing.T) {
	// Search by case-insensitive substring across name and help text.
	entries := []vconsole.ConVar{
		{Name: "sv_z", Help: "Fly speed"}, {Name: "sv_fly_b"}, {Name: "sv_a", Help: "how you FLY"}, {Name: "Fly_a", Command: true}, {Name: "sv_gravity"},
	}
	for limit, want := range map[int]string{10: "Fly_a sv_fly_b sv_a sv_z", 3: "Fly_a sv_fly_b sv_a", 1: "Fly_a"} {
		found, omitted := search(entries, "fLy", limit)
		var names []string
		for _, entry := range found {
			names = append(names, entry.Name)
		}
		if got := strings.Join(names, " "); got != want || len(found)+omitted != 4 {
			t.Errorf("limit %d: found %q and left out %d, want %q", limit, got, omitted, want)
		}
	}
	if found, omitted := search(entries, "nope", 1); found == nil || len(found) != 0 || omitted != 0 {
		t.Errorf("found %v and left out %d", found, omitted)
	}
}

// TestMissing names each variable without a value once.
func TestMissing(t *testing.T) {
	if got := missing(map[string]string{"a": ""}, []string{"c", "a", "b", "c"}); !slices.Equal(got, []string{"c", "b"}) {
		t.Errorf("got %q", got)
	}
}
