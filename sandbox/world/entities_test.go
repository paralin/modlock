package world

import (
	"math"
	"strings"
	"testing"

	"github.com/paralin/modlock/src/geometry"
	"github.com/paralin/modlock/src/wasm"
	"github.com/paralin/modlock/src/wasm/entities"
	"github.com/paralin/modlock/src/wasm/fields"
)

// board is the mod whose entities the tests create, with a content addon.
var board = &wasm.Manifest{Slug: "monopolis", Version: "1", ContentAddon: "monopolis_addon"}

// named returns the key values that give an entity a targetname.
func named(name string) []*entities.KeyValue {
	return []*entities.KeyValue{{Key: "targetname", Value: &entities.EntityValue{Value: &entities.EntityValue_Text{Text: name}}}}
}

// TestCreateEntity spawns a prop with a placement, key values and fields. It
// takes the first map handle, and the calls read back what it was given: the
// name without the prefab prefix, as the game drops it, and the model with the
// addon expanded.
func TestCreateEntity(t *testing.T) {
	// Spawn a prop.
	w := New(nil, discard)
	handle := mustCreate(t, w, board, &entities.EntityOptions{
		DesignerName: "prop_dynamic",
		Team:         4,
		Position:     &geometry.Vec3{X: 10, Y: 20, Z: 0.5},
		Facing:       &geometry.EulerAngles{Yaw: 90},
		KeyValues: []*entities.KeyValue{
			{Key: "targetname", Value: &entities.EntityValue{Value: &entities.EntityValue_Text{Text: "[PR#]go"}}},
			{Key: "model", Value: &entities.EntityValue{Value: &entities.EntityValue_Text{Text: "models/{addon}/tile_card_200x200.vmdl"}}},
			{Key: "solid", Value: &entities.EntityValue{Value: &entities.EntityValue_Integer{Integer: 0}}},
		},
		Fields: []*fields.FieldWrite{{
			ClassName: "CBaseEntity",
			Field:     "m_iHealth",
			Type:      fields.FieldType_FIELD_TYPE_INT32,
			Value:     &fields.FieldValue{Value: &fields.FieldValue_Number{Number: 40}},
		}},
	})

	// Find it by the name and class it was given, without the prefab prefix.
	if handle != FirstEntity {
		t.Fatalf("CreateEntity handle = %d, want %d", handle, FirstEntity)
	}
	if found := mustFindByName(t, w, board, "go"); len(found) != 1 || found[0] != handle {
		t.Fatalf("FindEntitiesByName(go) = %v, want [%d]", found, handle)
	}
	if found := mustFindByName(t, w, board, "[PR#]go"); len(found) != 0 {
		t.Fatalf("FindEntitiesByName([PR#]go) = %v, want none", found)
	}
	if found := mustFind(t, w, board, "prop_dynamic"); len(found) != 1 || found[0] != handle {
		t.Fatalf("FindEntities(prop_dynamic) = %v, want [%d]", found, handle)
	}

	// Read back its placement, identity and fields.
	place := mustPosition(t, w, board, handle)
	if place.GetPosition().GetX() != 10 || place.GetPosition().GetY() != 20 || place.GetPosition().GetZ() != 0.5 {
		t.Fatalf("position = %+v, want 10,20,0.5", place.GetPosition())
	}
	if place.GetFacing().GetYaw() != 90 {
		t.Fatalf("yaw = %v, want 90", place.GetFacing().GetYaw())
	}
	if name := mustName(t, w, board, handle); name != "go" {
		t.Fatalf("EntityName = %q, want go", name)
	}
	if class := mustClass(t, w, board, handle); class != "prop_dynamic" {
		t.Fatalf("EntityClass = %q, want prop_dynamic", class)
	}
	if model := mustText(t, w, board, handle, "m_ModelName"); model != "models/monopolis_addon/tile_card_200x200.vmdl" {
		t.Fatalf("m_ModelName = %q, want the addon expanded", model)
	}
	if health := mustFloat(t, w, board, handle, "m_iHealth"); health != 40 {
		t.Fatalf("m_iHealth = %v, want 40", health)
	}
	if team := mustFloat(t, w, board, handle, "m_iTeamNum"); team != 4 {
		t.Fatalf("m_iTeamNum = %v, want 4", team)
	}
}

// TestNamesIndex lists entities that share a name in the order they took it,
// lists none under the empty name, and moves an entity to the name a write
// gives it.
func TestNamesIndex(t *testing.T) {
	// Name two entities alike and leave a third unnamed.
	w := New(nil, discard)
	handle := mustCreate(t, w, board, &entities.EntityOptions{DesignerName: "prop_dynamic", KeyValues: named("go")})
	other := mustCreate(t, w, board, &entities.EntityOptions{DesignerName: "prop_dynamic", KeyValues: named("go")})
	if other == handle || other == 0 {
		t.Fatalf("second handle = %d, want a new non-zero handle", other)
	}
	if found := mustFindByName(t, w, board, "go"); len(found) != 2 || found[0] != handle || found[1] != other {
		t.Fatalf("FindEntitiesByName(go) = %v, want [%d %d]", found, handle, other)
	}
	unnamed := mustCreate(t, w, board, &entities.EntityOptions{DesignerName: "logic_relay"})
	if found := mustFindByName(t, w, board, ""); len(found) != 0 {
		t.Fatalf("FindEntitiesByName(empty) = %v, want none", found)
	}
	if found := mustFind(t, w, board, "logic_relay"); len(found) != 1 || found[0] != unnamed {
		t.Fatalf("FindEntities(logic_relay) = %v, want [%d]", found, unnamed)
	}

	// Renaming re-indexes. The old name loses this entity and keeps the other.
	mustCallOK(t, w, board, "WriteField", &fields.WriteFieldRequest{
		Entity:    handle,
		ClassName: "CBaseEntity",
		Field:     "m_iName",
		Type:      fields.FieldType_FIELD_TYPE_STRING,
		Value:     &fields.FieldValue{Value: &fields.FieldValue_Text{Text: "[PR#]jail"}},
	})
	if found := mustFindByName(t, w, board, "go"); len(found) != 1 || found[0] != other {
		t.Fatalf("after rename, go = %v, want [%d]", found, other)
	}
	if found := mustFindByName(t, w, board, "jail"); len(found) != 1 || found[0] != handle {
		t.Fatalf("after rename, jail = %v, want [%d]", found, handle)
	}
	if name := mustName(t, w, board, handle); name != "jail" {
		t.Fatalf("renamed EntityName = %q, want jail", name)
	}
}

// TestWriteEntity moves an entity by writing its origin, and reads back the
// list and the layout a write gave another, with the addon expanded.
func TestWriteEntity(t *testing.T) {
	// Move an entity.
	w := New(nil, discard)
	handle := mustCreate(t, w, board, &entities.EntityOptions{DesignerName: "prop_dynamic"})
	mustCallOK(t, w, board, "WriteField", &fields.WriteFieldRequest{
		Entity: handle,
		Field:  "origin",
		Type:   fields.FieldType_FIELD_TYPE_VECTOR,
		Value:  &fields.FieldValue{Value: &fields.FieldValue_Vector{Vector: &geometry.Vec3{X: 1, Y: 2, Z: 3}}},
	})
	if moved := mustPosition(t, w, board, handle); moved.GetPosition().GetX() != 1 || moved.GetPosition().GetZ() != 3 {
		t.Fatalf("origin write position = %+v, want 1,2,3", moved.GetPosition())
	}

	// Give another a list of targets.
	pano := mustCreate(t, w, board, &entities.EntityOptions{DesignerName: "info_offscreen_panorama_texture", KeyValues: named("pano_go")})
	mustCallOK(t, w, board, "WriteFieldList", &fields.WriteFieldListRequest{
		Entity:    pano,
		ClassName: "CInfoOffscreenPanoramaTexture",
		Field:     "m_TargetEntities",
		Type:      fields.FieldType_FIELD_TYPE_HANDLE,
		Values:    []*fields.FieldValue{{Value: &fields.FieldValue_Number{Number: float64(handle)}}},
	})
	got := mustList(t, w, board, pano, "m_TargetEntities", fields.FieldType_FIELD_TYPE_HANDLE)
	if len(got) != 1 || got[0].GetNumber() != float64(handle) {
		t.Fatalf("m_TargetEntities = %v, want [%d]", got, handle)
	}

	// Name its layout, which lies in the mod's addon.
	mustCallOK(t, w, board, "WriteField", &fields.WriteFieldRequest{
		Entity:    pano,
		ClassName: "CInfoOffscreenPanoramaTexture",
		Field:     "m_szLayoutFileName",
		Type:      fields.FieldType_FIELD_TYPE_STRING,
		Value:     &fields.FieldValue{Value: &fields.FieldValue_Text{Text: "file://{resources}/layout/{addon}/panel.xml"}},
	})
	if layout := mustText(t, w, board, pano, "m_szLayoutFileName"); layout != "file://{resources}/layout/monopolis_addon/panel.xml" {
		t.Fatalf("layout = %q, want the addon expanded", layout)
	}
}

// TestWriteMapEntity writes a map entity's fields as a spawned one's, and
// refuses to remove it.
func TestWriteMapEntity(t *testing.T) {
	// Find the map's panel.
	w := New(testMap(), discard)
	panel := mustFindByName(t, w, board, "go")
	if len(panel) != 1 {
		t.Fatalf("map go = %v, want 1", panel)
	}

	// Resize and rename it.
	mustCallOK(t, w, board, "WriteField", &fields.WriteFieldRequest{
		Entity: panel[0],
		Field:  "m_flWidth",
		Type:   fields.FieldType_FIELD_TYPE_FLOAT32,
		Value:  &fields.FieldValue{Value: &fields.FieldValue_Number{Number: 64}},
	})
	if width := mustFloat(t, w, board, panel[0], "width"); width != 64 {
		t.Fatalf("map width = %v, want 64", width)
	}
	mustCallOK(t, w, board, "WriteField", &fields.WriteFieldRequest{
		Entity: panel[0],
		Field:  "targetname",
		Type:   fields.FieldType_FIELD_TYPE_STRING,
		Value:  &fields.FieldValue{Value: &fields.FieldValue_Text{Text: "freeparking"}},
	})
	if found := mustFindByName(t, w, board, "go"); len(found) != 0 {
		t.Fatalf("renamed map entity still named go: %v", found)
	}
	if found := mustFindByName(t, w, board, "freeparking"); len(found) != 1 || found[0] != panel[0] {
		t.Fatalf("freeparking = %v, want [%d]", found, panel[0])
	}

	// The mod did not create it, so it stays.
	if reply := callMethod(w, board, "RemoveEntity", &entities.EntityRequest{Entity: panel[0]}); reply.GetError() != "the mod did not create the entity" {
		t.Fatalf("RemoveEntity(map) = %q, want the host's refusal", reply.GetError())
	}
	if found := mustFindByName(t, w, board, "freeparking"); len(found) != 1 {
		t.Fatalf("refused RemoveEntity dropped the map entity: %v", found)
	}
}

// TestRemoveEntity removes spawned entities by call and by input. A removed
// one is found no more, its handle is not used again, and the mod no longer
// owns it.
func TestRemoveEntity(t *testing.T) {
	// Remove one, which the mod cannot do twice.
	w := New(nil, discard)
	first := mustCreate(t, w, board, &entities.EntityOptions{DesignerName: "prop_dynamic", KeyValues: named("go")})
	if !mustAlive(t, w, board, "RemoveEntity", &entities.EntityRequest{Entity: first}) {
		t.Fatal("RemoveEntity reported the entity already gone")
	}
	if found := mustFindByName(t, w, board, "go"); len(found) != 0 {
		t.Fatalf("removed entity still found: %v", found)
	}
	if reply := callMethod(w, board, "RemoveEntity", &entities.EntityRequest{Entity: first}); reply.GetError() != "the mod did not create the entity" {
		t.Fatalf("second RemoveEntity = %q", reply.GetError())
	}

	// Kill the next, which the mod still owns until it removes it.
	again := mustCreate(t, w, board, &entities.EntityOptions{DesignerName: "prop_dynamic"})
	if again == first {
		t.Fatalf("CreateEntity reused handle %d", again)
	}
	if !mustAlive(t, w, board, "FireInput", &entities.FireInputRequest{Entity: again, Input: "Kill"}) {
		t.Fatal("Kill reported the entity already gone")
	}
	if found := mustFind(t, w, board, "prop_dynamic"); len(found) != 0 {
		t.Fatalf("killed entity still found: %v", found)
	}
	if mustAlive(t, w, board, "FireInput", &entities.FireInputRequest{Entity: again, Input: "Kill"}) {
		t.Fatal("Kill on a dead entity reported it alive")
	}
	if mustAlive(t, w, board, "RemoveEntity", &entities.EntityRequest{Entity: again}) {
		t.Fatal("RemoveEntity after Kill reported the entity still there")
	}
	if reply := callMethod(w, board, "RemoveEntity", &entities.EntityRequest{Entity: again}); reply.GetError() != "the mod did not create the entity" {
		t.Fatalf("RemoveEntity after it was forgotten = %q", reply.GetError())
	}
}

// TestFireInput leaves an entity in place for an input other than Kill, and
// for one the host refuses.
func TestFireInput(t *testing.T) {
	// Send an input the game takes.
	w := New(nil, discard)
	kept := mustCreate(t, w, board, &entities.EntityOptions{DesignerName: "prop_dynamic"})
	if !mustAlive(t, w, board, "FireInput", &entities.FireInputRequest{Entity: kept, Input: "AddCSSClass", Value: &entities.EntityValue{Value: &entities.EntityValue_Text{Text: "Entity_go"}}}) {
		t.Fatal("AddCSSClass reported the entity gone")
	}
	if found := mustFind(t, w, board, "prop_dynamic"); len(found) != 1 || found[0] != kept {
		t.Fatalf("AddCSSClass dropped the entity: %v", found)
	}

	// Refuse one that rewires the entity.
	if reply := callMethod(w, board, "FireInput", &entities.FireInputRequest{Entity: kept, Input: "AddOutput"}); reply.GetError() == "" {
		t.Fatal("AddOutput was accepted")
	}
	if found := mustFind(t, w, board, "prop_dynamic"); len(found) != 1 {
		t.Fatalf("refused AddOutput dropped the entity: %v", found)
	}
}

// TestRefusedEntities refuses the spawns and writes the host refuses, which
// leave nothing in the index.
func TestRefusedEntities(t *testing.T) {
	// Refuse a spawn with no class, or whose class or key value runs console
	// lines or scripts.
	w := New(nil, discard)
	if reply := callMethod(w, board, "CreateEntity", &entities.EntityOptions{}); reply.GetError() != "an entity needs a designer name" {
		t.Fatalf("empty CreateEntity = %q", reply.GetError())
	}
	if reply := callMethod(w, board, "CreateEntity", &entities.EntityOptions{DesignerName: "Point_ServerCommand"}); !strings.Contains(reply.GetError(), "point_servercommand") {
		t.Fatalf("point_servercommand = %q", reply.GetError())
	}
	if reply := callMethod(w, board, "CreateEntity", &entities.EntityOptions{
		DesignerName: "prop_dynamic",
		KeyValues:    []*entities.KeyValue{{Key: "vscripts", Value: &entities.EntityValue{Value: &entities.EntityValue_Text{Text: "evil.lua"}}}},
	}); !strings.Contains(reply.GetError(), "vscripts") {
		t.Fatalf("vscripts = %q", reply.GetError())
	}
	if found := mustFind(t, w, board, "point_servercommand"); len(found) != 0 {
		t.Fatalf("a refused class was indexed: %v", found)
	}

	// Refuse a placement the host, which places in float32, cannot hold.
	for _, x := range []float64{math.NaN(), 1e39} {
		if reply := callMethod(w, board, "CreateEntity", &entities.EntityOptions{
			DesignerName: "prop_dynamic",
			Position:     &geometry.Vec3{X: x},
		}); reply.GetError() != "entity placement is nonfinite" {
			t.Fatalf("placement at %v = %q", x, reply.GetError())
		}
	}

	// Refuse a write to a script field, and one to an entity that is gone.
	handle := mustCreate(t, w, board, &entities.EntityOptions{DesignerName: "prop_dynamic"})
	if reply := callMethod(w, board, "WriteField", &fields.WriteFieldRequest{
		Entity: handle,
		Field:  "m_iszPrivateVScripts",
		Type:   fields.FieldType_FIELD_TYPE_STRING,
		Value:  &fields.FieldValue{Value: &fields.FieldValue_Text{Text: "evil.lua"}},
	}); !strings.Contains(reply.GetError(), "m_iszPrivateVScripts") {
		t.Fatalf("script field = %q", reply.GetError())
	}
	if reply := callMethod(w, board, "WriteField", &fields.WriteFieldRequest{Entity: FirstEntity + 99, Field: "m_iHealth", Type: fields.FieldType_FIELD_TYPE_INT32, Value: &fields.FieldValue{Value: &fields.FieldValue_Number{Number: 1}}}); reply.GetError() != "no live entity has that handle" {
		t.Fatalf("stale WriteField = %q", reply.GetError())
	}
}
