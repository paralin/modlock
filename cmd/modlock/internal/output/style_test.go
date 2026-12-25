package output

import "testing"

// TestFrameFitsWhatIsSeen draws a box as wide as its widest line looks, so
// color codes do not push its side out.
func TestFrameFitsWhatIsSeen(t *testing.T) {
	got := indent(frame([]string{paint(true, bold+";"+green, "v1"), "run it"}, func(edge string) string { return edge }))
	const want = "  ╭──────────╮\n  │  \x1b[1;32mv1\x1b[0m      │\n  │  run it  │\n  ╰──────────╯\n"
	if got != want {
		t.Errorf("drew:\n%s\nwant:\n%s", got, want)
	}
	if got := visible(paint(true, red, "✗ é")); got != 3 {
		t.Errorf("the text fills %d columns, want 3", got)
	}
}
