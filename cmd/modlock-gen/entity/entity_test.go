package entity

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// smallDump is a small game dump: an entity whose child redeclares a field with
// another type, a boxed and a listed field, an input, two designer names of which
// one died in the survey, and a console.
var smallDump = map[string]string{
	"schemas.json": `{"classes": [
		{"name": "CEntityInstance", "module": "server"},
		{"name": "GameTime_t", "module": "server", "metadata": ["MIsBoxedFloatType"], "fields": [{"name": "m_Value", "type": "float32"}]},
		{"name": "CBaseEntity", "module": "server", "bases": [{"name": "CEntityInstance"}], "fields": [
			{"name": "m_iHealth", "type": "int32"},
			{"name": "m_flSpawn", "type": "GameTime_t"},
			{"name": "m_hOwner", "type": "CHandle< CBaseEntity >"},
			{"name": "m_angles", "type": "QAngle"},
			{"name": "m_ids", "type": "CUtlVector< uint64 >"},
			{"name": "m_map", "type": "CUtlMap< int32, int32 >"}]},
		{"name": "CChild", "module": "server", "bases": [{"name": "CBaseEntity"}], "fields": [{"name": "m_iHealth", "type": "CUtlString"}]}
	]}`,
	"entities.json": `{
		"classes": [
			{"designerName": "child_one", "className": "CChild", "dataMap": "CChild"},
			{"designerName": "child_two", "className": "CChild", "dataMap": "CChild"}],
		"dataMaps": [
			{"name": "CBaseEntity", "keyValues": [{"name": "angles", "type": "KEY_TYPE_QANGLE", "count": 1}]},
			{"name": "CChild", "base": "CBaseEntity", "keyValues": [
				{"name": "angles", "type": "KEY_TYPE_QANGLE", "count": 1},
				{"name": "speed", "type": "KEY_TYPE_FLOAT32", "count": 1}]}],
		"inputs": [{"name": "Hurt", "description": "Hurts it", "parameters": [{"name": "amount", "type": "PVAL_INT"}]}]
	}`,
	"survey.json": `{"constructions": [
		{"designerName": "child_one", "subclass": "child_tier1", "status": "CONSTRUCTION_STATUS_ALIVE"},
		{"designerName": "child_two"}]}`,
	"console.json": `{
		"variables": [
			{"name": "sv_cheats", "type": "CONSOLE_VARIABLE_TYPE_BOOL", "help": "Allow cheats"},
			{"name": "sv_unknown", "type": "CONSOLE_VARIABLE_TYPE_UNKNOWN"}],
		"commands": [{"name": "kick"}]
	}`,
}

// TestFiles checks what each library declares for a small game.
func TestFiles(t *testing.T) {
	// Read the dump and write the libraries.
	dir := t.TempDir()
	for name, text := range smallDump {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	game, err := Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	files, err := game.Files()
	if err != nil {
		t.Fatal(err)
	}

	// Find each declaration.
	for name, wants := range map[string][]string{
		"js/src/entities.ts": {
			"  get m_flSpawn(): number | undefined {\n", "  get m_ids(): bigint[] {\n", "  get m_hOwner(): CBaseEntity | undefined {\n",
			"  /** Hurts it. */\n  inputHurt(value: number, activator?: number): boolean {\n", "\nexport class CChild extends CBaseEntity {}\n",
			"  child_one: { make: CChild, keys: keysCChild, subclass: 'child_tier1' } as", "const tableCChild = {\n  speed: 'number',\n} as const\n",
		},
		"js/src/console.ts": {"  /** Allow cheats. */\n  sv_cheats: boolean\n", "  kick: true\n"},
		"luau/modlock/entities.luau": {
			"\tm_angles: modlock.Angles?,\n", "\tm_ids = \"list:uint64\",\n", "\nexport type CChild = CBaseEntity\ndescribe(\"CChild\", \"CBaseEntity\", {})\n",
		},
		"luau/modlock/console.luau": {"type BooleanVariable0 =\n\t| \"sv_cheats\"\n"},
		"python/modlock/entities.py": {
			"    m_hOwner: CBaseEntity | None\n", "    m_ids: list[int]\n", "\nclass CChild(CBaseEntity):\n    pass\n",
			"    \"child_one\": (\"CChild\", \"CChild\", \"child_tier1\"),\n",
		},
		"python/modlock/console.py": {"        # Allow cheats.\n        \"sv_cheats\": bool,\n"},
		"mod/entity/classes.go": {
			"func (e CBaseEntity) IHealth() Number[int32] {", "func (e CChild) IHealth() Text {", "func (e CBaseEntity) Ids() List[uint64] {",
		},
		"mod/entity/inputs.go":     {"func (e CBaseEntity) InputHurt(value int32) (bool, error) {"},
		"mod/entity/keys.go":       {"type CChildKeys struct {\n\tCBaseEntityKeys\n\tSpeed *float32 `key:\"speed\"`\n}"},
		"mod/entity/designers.go":  {"var ChildOne = Designer[CChild, CChildKeys]{\"child_one\", \"child_tier1\"}\n"},
		"mod/console/variables.go": {"// SvCheats: Allow cheats.\nvar SvCheats = Variable[bool]{\"sv_cheats\"}\n"},
		"mod/console/commands.go":  {"var Kick = Command{\"kick\"}\n"},
	} {
		for _, want := range wants {
			if !strings.Contains(string(files[name]), want) {
				t.Errorf("%s lacks %q", name, want)
			}
		}
	}

	// Leave out what the host cannot read, set or create.
	for name, data := range files {
		for _, unwanted := range []string{"m_map", "child_two", "ChildTwo", "sv_unknown", "SvUnknown"} {
			if bytes.Contains(data, []byte(unwanted)) {
				t.Errorf("%s names %s", name, unwanted)
			}
		}
	}
}

// TestFilesMatchRepository checks that the repository holds what its game dump
// generates.
func TestFilesMatchRepository(t *testing.T) {
	t.Chdir("../../..")
	game, err := Read("data/dump")
	if err != nil {
		t.Fatal(err)
	}
	files, err := game.Files()
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range files {
		got, err := os.ReadFile(name)
		if err != nil {
			t.Error(err)
		} else if !bytes.Equal(got, want) {
			t.Errorf("%s is stale; run go run ./cmd/modlock-gen entities", name)
		}
	}
}
