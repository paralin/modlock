package panorama

import (
	"strings"
	"testing"

	"github.com/paralin/modlock/source2/kv3"
	"github.com/paralin/modlock/source2/resource"
)

// TestSharedString reads a layout whose nodes share one long string: checking
// it for scripts takes memory in proportion to the layout, and printing it
// stops instead of repeating the string for every node.
func TestSharedString(t *testing.T) {
	// Give 8,192 labels the same 64 KiB text, half a gigabyte once printed.
	label := []byte(`<Label text="` + strings.Repeat("a", 64<<10) + `" />`)
	node, err := parse(label)
	if err != nil {
		t.Fatal(err)
	}
	labels := make([]any, 8192)
	for i := range labels {
		labels[i] = node.node()
	}
	compiled := layoutOf(t, withChildren(kv3.Object{{Key: "eType", Value: "ROOT"}}, labels, []any{}))

	// Check it within a limit far below the printed length.
	limit := kv3.Limit(64 << 20)
	if Scripted(compiled, &limit) {
		t.Error("a layout that only draws counts as scripted")
	}
	if text, err := Decompile(compiled); err == nil {
		t.Errorf("printed %d bytes", len(text))
	}

	// A spent limit leaves the layout unread, so it counts as scripted.
	limit = 1
	if !Scripted(compiled, &limit) {
		t.Error("an unread layout counts as plain")
	}
}

// TestStyleNesting prints a sheet whose blocks nest deeply as text in
// proportion to the sheet.
func TestStyleNesting(t *testing.T) {
	const depth = 20_000
	data := append(make([]byte, 6), strings.Repeat("{", depth)+strings.Repeat("}", depth)...)
	compiled, err := resource.Write(0, []resource.Block{{Tag: "DATA", Data: data}})
	if err != nil {
		t.Fatal(err)
	}
	if text, err := DecompileStyle(compiled); err != nil || len(text) > 50*depth {
		t.Fatalf("printed %d bytes from %d: %v", len(text), len(compiled), err)
	}
}

// TestScripted judges each way a layout runs code, and names that could hide
// one.
func TestScripted(t *testing.T) {
	// Judge layouts as Compile writes them.
	for source, want := range map[string]bool{
		`<root><Panel id="a" hittest="false"><Label text="on" on="1"/></Panel></root>`:            false,
		`<root><styles><include src="s2r://panorama/styles/a.vcss_c"/></styles><Panel/></root>`:   false,
		`<root><scripts/><Panel/></root>`:                                                         false,
		`<root><scripts><include src="s2r://panorama/scripts/a.vjs_c"/></scripts><Panel/></root>`: true,
		`<root><scripts><script>a()</script></scripts></root>`:                                    true,
		`<root><Panel><Panel><script>a()</script></Panel></Panel></root>`:                         true,
		`<root><Panel><SCRIPT/></Panel></root>`:                                                   true,
		`<root><Panel><Button onactivate="a()"/></Panel></root>`:                                  true,
		`<root><snippets><snippet name="a"><Button OnLoad="a()"/></snippet></snippets></root>`:    true,
		`<root><Panel x:onload="a()"/></root>`:                                                    true,
	} {
		compiled, err := Compile("mymod", "panorama/layout/a.xml", []byte(source), nil)
		if err != nil {
			t.Fatal(source, err)
		}
		limit := kv3.DefaultLimit
		if got := Scripted(compiled, &limit); got != want {
			t.Errorf("Scripted is %v for %s", got, source)
		}
	}

	// Judge nodes only another compiler could write.
	for name, node := range map[string]kv3.Object{
		"an unknown kind":     {{Key: "eType", Value: "OTHER"}},
		"no kind":             {},
		"no name":             {{Key: "eType", Value: "PANEL"}},
		"a name with markup":  {{Key: "eType", Value: "PANEL"}, {Key: "name", Value: `Panel onload="a()"`}},
		"a name that is long": {{Key: "eType", Value: "PANEL"}, {Key: "name", Value: strings.Repeat("a", maxElementName+1)}},
	} {
		limit := kv3.DefaultLimit
		if !Scripted(layoutOf(t, node), &limit) {
			t.Errorf("a node with %s counts as plain", name)
		}
	}
}

// layoutOf compiles a layout whose root is node.
func layoutOf(t *testing.T, node kv3.Object) []byte {
	t.Helper()
	tree, err := kv3.Encode(kv3.Object{{Key: "m_AST", Value: kv3.Object{{Key: "m_pRoot", Value: node}}}})
	if err != nil {
		t.Fatal(err)
	}
	compiled, err := resource.Write(0, []resource.Block{{Tag: "LaCo", Data: tree}})
	if err != nil {
		t.Fatal(err)
	}
	return compiled
}
