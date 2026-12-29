package scriptc

import (
	"bytes"
	"strings"
	"testing"
)

// entityModule is an entity module as the generator lays one out.
const entityModule = `import { createEntity } from 'modlock'

export class Root {
  readonly handle: number
}

function put(entity: Root): void {}

/** Pawn refers to Weapon, and names 'Lamp' in a string alone. */
export class Pawn extends Root {
  get weapon(): Weapon | undefined {
    return read('Lamp')
  }
}

export class Weapon extends Root {
  set owner(value: Root) {
    put(this)
  }
}

export class Lamp extends Root {}

export class Door extends Root {}

const keysLamp = {
  color: 'color',
}

export type DesignerName = keyof typeof designers

export function create<D extends DesignerName>(name: D): Root {
  return new designers[name].make()
}

const designers = {
  door: { make: Door, keys: {} },
  lamp: { make: Lamp, keys: keysLamp },
}
`

// declared returns the names module declares, in order.
func declared(module []byte) string {
	var names []string
	for _, match := range declarationPattern.FindAllSubmatch(module, -1) {
		names = append(names, string(match[1]))
	}
	return strings.Join(names, " ")
}

// TestTrimEntities checks which declarations each way of using the entity
// module keeps, and that every one kept stays on its line.
func TestTrimEntities(t *testing.T) {
	const (
		every = "Root put Pawn Weapon Lamp Door keysLamp DesignerName create designers"
		lamp  = "Root Lamp keysLamp DesignerName create designers"
		both  = "Root Lamp Door keysLamp DesignerName create designers"
	)
	for name, test := range map[string]struct{ code, want string }{
		"a class and what it refers to":  {"import { Pawn } from 'modlock/entities'", "Root put Pawn Weapon"},
		"a type under another name":      {"import { log } from 'modlock'\nimport { type Weapon as Gun } from 'modlock/entities'", "Root put Weapon"},
		"an import of types":             {"import type { Door, } from \"modlock/entities\"", "Root Door"},
		"a designer name":                {"import { create } from 'modlock/entities'\ncreate('lamp', {})", lamp},
		"a renamed create":               {"import { create as make } from 'modlock/entities'\nmake(\n  'lamp')\nObject.create(null)", lamp},
		"two designer names":             {"import { create } from 'modlock/entities'\n`${create('lamp')}`\ncreate('door')", both},
		"a computed designer name":       {"import { create } from 'modlock/entities'\ncreate('lamp')\ncreate(name)", both},
		"a designer name built from one": {"import { create } from 'modlock/entities'\ncreate('lamp' + kind as any, {})", both},
		"a cast designer name":           {"import { create } from 'modlock/entities'\ncreate('lamp' as any)", both},
		"create as a value":              {"import { create } from 'modlock/entities'\nspawn(create)", both},
		"every designer name":            {"import { create, type DesignerName } from 'modlock/entities'\ncreate('lamp')", both},
		"an unknown designer name":       {"import { create } from 'modlock/entities'\ncreate('sofa')", every},
		"an unknown class":               {"import { Sofa } from 'modlock/entities'", every},
		"a namespace":                    {"import * as entities from 'modlock/entities'", every},
		"a re-export":                    {"export { Pawn } from 'modlock/entities'", every},
		"a dynamic import":               {"await import('modlock/entities')", every},
	} {
		// Trim the module to the use.
		var uses EntityUses
		if err := uses.Add([]byte(test.code), false); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !uses.Any() {
			t.Errorf("%s: uses nothing", name)
		}
		trimmed, err := TrimEntities([]byte(entityModule), &uses)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := declared(trimmed); got != test.want {
			t.Errorf("%s keeps %q, want %q", name, got, test.want)
		}

		// Compare it with the module line by line.
		whole, kept := strings.Split(entityModule, "\n"), bytes.Split(trimmed, []byte("\n"))
		if len(kept) != len(whole) {
			t.Fatalf("%s: %d lines, want %d", name, len(kept), len(whole))
		}
		for i, line := range kept {
			if len(line) > 0 && string(line) != whole[i] {
				t.Errorf("%s: line %d is %q, want %q", name, i+1, line, whole[i])
			}
		}
	}
}

// TestEntityUsesNothing checks that naming the module without importing it, as
// a comment or a test's mock does, uses nothing of it.
func TestEntityUsesNothing(t *testing.T) {
	for _, code := range []string{"", "// from 'modlock/entities'", "mock.module('modlock/entities', () => ({ create }))"} {
		var uses EntityUses
		if err := uses.Add([]byte(code), false); err != nil {
			t.Fatal(err)
		}
		if uses.Any() {
			t.Errorf("%q uses the module", code)
		}
	}
}
