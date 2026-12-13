package scriptc

import (
	"strings"
	"testing"
)

// TestLowerJSX checks the call each JSX form lowers to.
func TestLowerJSX(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"no JSX", "const a = b < c && d > e / 2\n", "const a = b < c && d > e / 2\n"},
		{"intrinsic", `const a = <panel style={s} />`, "const a = " + el("panel", "{ style: s }")},
		{"string attribute and flag", `x(<button data="a &amp; b" wide />)`, "x(" + el("button", `{ data: "a & b", wide: true }`) + ")"},
		{"text", "f(<label>\n  Hello,\n  world  </label>)", "f(" + el("label", `{ children: "Hello, world  " }`) + "\n\n)"},
		{"children", `<panel>{a}<label>b</label>{/* none */}</panel>`, el("panel", "{ children: [a, "+el("label", `{ children: "b" }`)+"] }")},
		{"nested expression", `<panel>{on && <image src={` + "`${p}/x`" + `} />}</panel>`, el("panel", "{ children: on && "+el("image", "{ src: `${p}/x` }")+" }")},
		{"component", `<Card width={2} key={k}>{c}</Card>`, `__modlockJsx("fragment", { children: __modlockRender(Card, { width: 2, children: c }) }, k)`},
		{"zero parameter component", `const Rule = () => <panel />; const a = <Rule />`, "const Rule = () => " + el("panel", "{}") + `; const a = __modlockJsx("fragment", { children: __modlockRender(Rule, {}) })`},
		{"optional props component", `const Rule = (p: { wide?: boolean }) => <panel />; const a = <Rule />`, "const Rule = (p: { wide?: boolean }) => " + el("panel", "{}") + `; const a = __modlockJsx("fragment", { children: __modlockRender(Rule, {}) })`},
		{"fragment", `<><label>a</label>b</>`, `__modlockJsx("fragment", { children: [` + el("label", `{ children: "a" }`) + `, "b"] })`},
		{"spread", `<panel {...rest} />`, el("panel", "{ ...rest }")},
		{"comments in a tag", "<panel // line\n  a={1} /* block */ b={2}\n/>", el("panel", "{ a: 1, b: 2 }") + "\n\n"},
		{"generic arrow", `const id = <T,>(v: T) => v`, `const id = <T,>(v: T) => v`},
		{"regexp and comment", "const r = /<a>/g // <b>\n", "const r = /<a>/g // <b>\n"},
		{"type arguments", `const m = new Map<string, number>()`, `const m = new Map<string, number>()`},
		{"return", "return (\n  <label>a</label>\n)", "return (\n  " + el("label", `{ children: "a" }`) + "\n)"},
		{"lines", "<panel>\n<label>a</label>\n</panel>\nnext", el("panel", "{ children: "+el("label", `{ children: "a" }`)+" }") + "\n\n\nnext"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Lower the case.
			got, err := Lower([]byte(c.in), true)
			if err != nil {
				t.Fatal(err)
			}

			// Compare the whole file, with its import, and its line count.
			want := c.want
			if want != c.in {
				want = jsxImport + want
			}
			if string(got) != want {
				t.Errorf("got\n%s\nwant\n%s", got, want)
			}
			if lines := strings.Count(string(got), "\n"); lines != strings.Count(c.in, "\n") {
				t.Errorf("lowered to %d lines, want %d", lines, strings.Count(c.in, "\n"))
			}
		})
	}
}

// TestLowerJSXErrors checks that malformed JSX fails with its line.
func TestLowerJSXErrors(t *testing.T) {
	for _, in := range []string{"f(\n<panel>", "<panel></label>", "<panel a=>"} {
		if _, err := Lower([]byte(in), true); err == nil {
			t.Errorf("%q lowered without an error", in)
		}
	}
}

// TestLowerJSONImports checks which imports of a JSON module gain the type
// attribute, and that each file keeps its lines.
func TestLowerJSONImports(t *testing.T) {
	const with = " with { type: 'json' }"
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"default import", "import table from '../data/table.json'\n", "import table from '../data/table.json'" + with + "\n"},
		{"double quotes", `import table from "./table.json";`, `import table from "./table.json"` + with + ";"},
		{"side effect", "import './table.json'\n", "import './table.json'" + with + "\n"},
		{"re-export", "export { default as table } from './table.json'\n", "export { default as table } from './table.json'" + with + "\n"},
		{"namespace", "import * as table from './table.json'", "import * as table from './table.json'" + with},
		{"attributed", "import table from './table.json' with { type: 'json' }", "import table from './table.json' with { type: 'json' }"},
		{"attributed on the next line", "import table from './table.json'\n  with { type: 'json' }", "import table from './table.json'\n  with { type: 'json' }"},
		{"asserted", "import table from './table.json' assert { type: 'json' }", "import table from './table.json' assert { type: 'json' }"},
		{"type only", "import type Table from './table.json'\nimport t from './t.json'", "import type Table from './table.json'\nimport t from './t.json'" + with},
		{"not JSON", "import { a } from './a.js'\nimport b from './b.json.ts'", "import { a } from './a.js'\nimport b from './b.json.ts'"},
		{"dynamic import", "const t = await import('./table.json')", "const t = await import('./table.json')"},
		{"string, comment and template", "const f = 'x.json' // from 'y.json'\nlog(`from '${'z.json'}'`)", "const f = 'x.json' // from 'y.json'\nlog(`from '${'z.json'}'`)"},
		{"generic call stays", "const m = new Map<string, number>()\nimport t from './t.json'", "const m = new Map<string, number>()\nimport t from './t.json'" + with},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := Lower([]byte(c.in), false)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != c.want {
				t.Errorf("got\n%s\nwant\n%s", got, c.want)
			}
			if lines := strings.Count(string(got), "\n"); lines != strings.Count(c.in, "\n") {
				t.Errorf("lowered to %d lines, want %d", lines, strings.Count(c.in, "\n"))
			}
		})
	}

	// A TSX file gains both the attribute and the jsx import.
	got, err := Lower([]byte("import t from './t.json'\nconst a = <panel />"), true)
	if err != nil {
		t.Fatal(err)
	}
	if want := jsxImport + "import t from './t.json'" + with + "\nconst a = " + el("panel", "{}"); string(got) != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// el returns the call an intrinsic element of type name lowers to, its props
// typed as that element's.
func el(name, props string) string {
	return `__modlockJsx("` + name + `", (` + props + ` satisfies __ModlockJSX.IntrinsicElements["` + name + `"]))`
}
