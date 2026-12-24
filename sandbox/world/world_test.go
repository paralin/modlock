package world

import (
	"math"
	"strings"
	"testing"

	"github.com/paralin/modlock/sandbox/hostcall"
	"github.com/paralin/modlock/src/geometry"
	"github.com/paralin/modlock/src/wasm"
	"github.com/paralin/modlock/src/wasm/entities"
	"github.com/paralin/modlock/src/wasm/fields"
	"github.com/paralin/modlock/src/wasm/npcs"
	objectspb "github.com/paralin/modlock/src/wasm/objects"
)

// testMap is a map's entities as its keyvalues give them: two panels with text
// values, as a fixture has, and a prefab's panel with numbers, as a compiled
// lump has.
func testMap() []map[string]any {
	return []map[string]any{{
		"targetname": "go",
		"classname":  "point_clientui_world_panel",
		"origin":     []any{625.0, -700.0, 0.1},
		"width":      "200",
		"height":     "200",
	}, {
		"targetname": "brown1",
		"classname":  "point_clientui_world_panel",
		"origin":     []any{500.0, -700.0, 0.1},
		"width":      "125",
	}, {
		"targetname": "[PR#]start",
		"classname":  "info_target",
		"origin":     "10 20 30",
		"angles":     "0 90 0",
		"width":      int64(64),
	}}
}

// TestMapEntities finds the map's entities by name and class, and reads their
// placement and fields through the generic schema table.
func TestMapEntities(t *testing.T) {
	w := New(testMap())
	manifest := &wasm.Manifest{Slug: "test"}

	// FindEntitiesByName matches the stored name exactly, as the game does.
	// Handles stay stable from FirstEntity.
	goHandles := mustFindByName(t, w, manifest, "go")
	if len(goHandles) != 1 || goHandles[0] != FirstEntity {
		t.Fatalf("FindEntitiesByName(go) = %v, want [%d]", goHandles, FirstEntity)
	}
	if found := mustFindByName(t, w, manifest, "missing"); len(found) != 0 {
		t.Fatalf("FindEntitiesByName(missing) = %v, want none", found)
	}
	placement := mustPosition(t, w, manifest, goHandles[0])
	if placement.GetPosition().GetX() != 625 || placement.GetPosition().GetY() != -700 || placement.GetPosition().GetZ() != 0.1 {
		t.Fatalf("go position = %+v, want 625,-700,0.1", placement.GetPosition())
	}
	if name := mustName(t, w, manifest, goHandles[0]); name != "go" {
		t.Fatalf("EntityName = %q, want go", name)
	}
	if class := mustClass(t, w, manifest, goHandles[0]); class != "point_clientui_world_panel" {
		t.Fatalf("EntityClass designer = %q, want point_clientui_world_panel", class)
	}

	// ReadField maps m_flWidth and m_flHeight through the generic table,
	// and accepts the keyvalue name itself.
	for field, want := range map[string]float64{"m_flWidth": 200, "m_flHeight": 200, "width": 200} {
		if got := mustFloat(t, w, manifest, goHandles[0], field); got != want {
			t.Fatalf("%s = %v, want %v", field, got, want)
		}
	}

	// A stale handle, an unknown type and a request that does not decode
	// answer as the host does, and another part's method is not answered.
	if reply := callMethod(w, manifest, "EntityName", &entities.EntityRequest{Entity: FirstEntity + 99}); reply.GetError() != "no live entity has that handle" {
		t.Fatalf("stale EntityName answered %q", reply.GetError())
	}
	if reply := callMethod(w, manifest, "ReadField", &fields.ReadFieldRequest{Entity: goHandles[0], Field: "width"}); reply.GetError() != "the field type is unknown" {
		t.Fatalf("untyped ReadField answered %q", reply.GetError())
	}
	if reply := w.Answer(manifest, &wasm.Call{Method: "EntityName", Request: []byte{0xff}}); reply.GetError() != "the EntityName request is malformed" {
		t.Fatalf("malformed EntityName answered %q", reply.GetError())
	}
	if reply := w.Answer(manifest, &wasm.Call{Method: "Teleport"}); reply != nil {
		t.Fatalf("Teleport answered %v, want no answer", reply)
	}

	// Two panels share a class, and each keeps its own place.
	if panels := mustFind(t, w, manifest, "point_clientui_world_panel"); len(panels) != 2 {
		t.Fatalf("FindEntities(point_clientui_world_panel) = %v, want 2", panels)
	}
	brown := mustFindByName(t, w, manifest, "brown1")
	if len(brown) != 1 {
		t.Fatalf("FindEntitiesByName(brown1) = %v, want 1", brown)
	}
	if place := mustPosition(t, w, manifest, brown[0]); place.GetPosition().GetX() != 500 || place.GetPosition().GetY() != -700 {
		t.Fatalf("brown1 position = %+v, want 500,-700", place.GetPosition())
	}

	// A lump stores [PR#]start, a prefab's name, which the game finds only as
	// start. Its placement is text and its width a number.
	handles := mustFindByName(t, w, manifest, "start")
	if len(handles) != 1 {
		t.Fatalf("FindEntitiesByName(start) = %v, want 1", handles)
	}
	if found := mustFindByName(t, w, manifest, "[PR#]start"); len(found) != 0 {
		t.Fatalf("FindEntitiesByName([PR#]start) = %v, want none", found)
	}
	if name := mustName(t, w, manifest, handles[0]); name != "start" {
		t.Fatalf("EntityName = %q, want start", name)
	}
	if width := mustFloat(t, w, manifest, handles[0], "m_flWidth"); width != 64 {
		t.Fatalf("m_flWidth = %v, want 64", width)
	}
	if place := mustPosition(t, w, manifest, handles[0]); place.GetPosition().GetZ() != 30 || place.GetFacing().GetYaw() != 90 {
		t.Fatalf("start placement = %+v, want z 30 and yaw 90", place)
	}
}

// TestRuntimeEntities creates entities the way a mod does and reads them
// back through the sandbox's own calls: find, position, fields, rename,
// lists, remove and Kill.
func TestRuntimeEntities(t *testing.T) {
	w := New(nil)
	manifest := &wasm.Manifest{Slug: "monopolis", Version: "1", ContentAddon: "monopolis_addon"}

	// A spawned prop takes the first map handle and is found by the name and
	// class it was given. The prefab prefix is dropped, as the game drops it.
	handle := mustCreate(t, w, manifest, &entities.EntityOptions{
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
	if handle != FirstEntity {
		t.Fatalf("CreateEntity handle = %d, want %d", handle, FirstEntity)
	}
	if found := mustFindByName(t, w, manifest, "go"); len(found) != 1 || found[0] != handle {
		t.Fatalf("FindEntitiesByName(go) = %v, want [%d]", found, handle)
	}
	if found := mustFindByName(t, w, manifest, "[PR#]go"); len(found) != 0 {
		t.Fatalf("FindEntitiesByName([PR#]go) = %v, want none", found)
	}
	if found := mustFind(t, w, manifest, "prop_dynamic"); len(found) != 1 || found[0] != handle {
		t.Fatalf("FindEntities(prop_dynamic) = %v, want [%d]", found, handle)
	}
	place := mustPosition(t, w, manifest, handle)
	if place.GetPosition().GetX() != 10 || place.GetPosition().GetY() != 20 || place.GetPosition().GetZ() != 0.5 {
		t.Fatalf("position = %+v, want 10,20,0.5", place.GetPosition())
	}
	if place.GetFacing().GetYaw() != 90 {
		t.Fatalf("yaw = %v, want 90", place.GetFacing().GetYaw())
	}
	if name := mustName(t, w, manifest, handle); name != "go" {
		t.Fatalf("EntityName = %q, want go", name)
	}
	if class := mustClass(t, w, manifest, handle); class != "prop_dynamic" {
		t.Fatalf("EntityClass = %q, want prop_dynamic", class)
	}
	if model := mustText(t, w, manifest, handle, "m_ModelName"); model != "models/monopolis_addon/tile_card_200x200.vmdl" {
		t.Fatalf("m_ModelName = %q, want the addon expanded", model)
	}
	if health := mustFloat(t, w, manifest, handle, "m_iHealth"); health != 40 {
		t.Fatalf("m_iHealth = %v, want 40", health)
	}
	if team := mustFloat(t, w, manifest, handle, "m_iTeamNum"); team != 4 {
		t.Fatalf("m_iTeamNum = %v, want 4", team)
	}

	// A second entity with the same name is listed after the first, and an
	// unnamed one is not found by the empty name.
	other := mustCreate(t, w, manifest, &entities.EntityOptions{
		DesignerName: "prop_dynamic",
		KeyValues: []*entities.KeyValue{
			{Key: "targetname", Value: &entities.EntityValue{Value: &entities.EntityValue_Text{Text: "go"}}},
		},
	})
	if other == handle || other == 0 {
		t.Fatalf("second handle = %d, want a new non-zero handle", other)
	}
	if found := mustFindByName(t, w, manifest, "go"); len(found) != 2 || found[0] != handle || found[1] != other {
		t.Fatalf("FindEntitiesByName(go) = %v, want [%d %d]", found, handle, other)
	}
	unnamed := mustCreate(t, w, manifest, &entities.EntityOptions{DesignerName: "logic_relay"})
	if found := mustFindByName(t, w, manifest, ""); len(found) != 0 {
		t.Fatalf("FindEntitiesByName(empty) = %v, want none", found)
	}
	if found := mustFind(t, w, manifest, "logic_relay"); len(found) != 1 || found[0] != unnamed {
		t.Fatalf("FindEntities(logic_relay) = %v, want [%d]", found, unnamed)
	}

	// Renaming re-indexes. The old name loses this entity and keeps the other.
	mustWrite(t, w, manifest, &fields.WriteFieldRequest{
		Entity:    handle,
		ClassName: "CBaseEntity",
		Field:     "m_iName",
		Type:      fields.FieldType_FIELD_TYPE_STRING,
		Value:     &fields.FieldValue{Value: &fields.FieldValue_Text{Text: "[PR#]jail"}},
	})
	if found := mustFindByName(t, w, manifest, "go"); len(found) != 1 || found[0] != other {
		t.Fatalf("after rename, go = %v, want [%d]", found, other)
	}
	if found := mustFindByName(t, w, manifest, "jail"); len(found) != 1 || found[0] != handle {
		t.Fatalf("after rename, jail = %v, want [%d]", found, handle)
	}
	if name := mustName(t, w, manifest, handle); name != "jail" {
		t.Fatalf("renamed EntityName = %q, want jail", name)
	}

	// A placement write moves the entity, and a list round-trips.
	mustWrite(t, w, manifest, &fields.WriteFieldRequest{
		Entity: handle,
		Field:  "origin",
		Type:   fields.FieldType_FIELD_TYPE_VECTOR,
		Value:  &fields.FieldValue{Value: &fields.FieldValue_Vector{Vector: &geometry.Vec3{X: 1, Y: 2, Z: 3}}},
	})
	if moved := mustPosition(t, w, manifest, handle); moved.GetPosition().GetX() != 1 || moved.GetPosition().GetZ() != 3 {
		t.Fatalf("origin write position = %+v, want 1,2,3", moved.GetPosition())
	}
	pano := mustCreate(t, w, manifest, &entities.EntityOptions{DesignerName: "info_offscreen_panorama_texture", KeyValues: []*entities.KeyValue{
		{Key: "targetname", Value: &entities.EntityValue{Value: &entities.EntityValue_Text{Text: "pano_go"}}},
	}})
	mustWriteList(t, w, manifest, &fields.WriteFieldListRequest{
		Entity:    pano,
		ClassName: "CInfoOffscreenPanoramaTexture",
		Field:     "m_TargetEntities",
		Type:      fields.FieldType_FIELD_TYPE_HANDLE,
		Values:    []*fields.FieldValue{{Value: &fields.FieldValue_Number{Number: float64(handle)}}},
	})
	got := mustList(t, w, manifest, pano, "m_TargetEntities", fields.FieldType_FIELD_TYPE_HANDLE)
	if len(got) != 1 || got[0].GetNumber() != float64(handle) {
		t.Fatalf("m_TargetEntities = %v, want [%d]", got, handle)
	}
	mustWrite(t, w, manifest, &fields.WriteFieldRequest{
		Entity:    pano,
		ClassName: "CInfoOffscreenPanoramaTexture",
		Field:     "m_szLayoutFileName",
		Type:      fields.FieldType_FIELD_TYPE_STRING,
		Value:     &fields.FieldValue{Value: &fields.FieldValue_Text{Text: "file://{resources}/layout/{addon}/panel.xml"}},
	})
	if layout := mustText(t, w, manifest, pano, "m_szLayoutFileName"); layout != "file://{resources}/layout/monopolis_addon/panel.xml" {
		t.Fatalf("layout = %q, want the addon expanded", layout)
	}

	// A map entity accepts the same field writes, and RemoveEntity leaves it
	// alone. The map's go is the panel, not the spawned prop.
	mapSession := New(testMap())
	panel := mustFindByName(t, mapSession, manifest, "go")
	if len(panel) != 1 {
		t.Fatalf("map go = %v, want 1", panel)
	}
	mustWrite(t, mapSession, manifest, &fields.WriteFieldRequest{
		Entity: panel[0],
		Field:  "m_flWidth",
		Type:   fields.FieldType_FIELD_TYPE_FLOAT32,
		Value:  &fields.FieldValue{Value: &fields.FieldValue_Number{Number: 64}},
	})
	if width := mustFloat(t, mapSession, manifest, panel[0], "width"); width != 64 {
		t.Fatalf("map width = %v, want 64", width)
	}
	mustWrite(t, mapSession, manifest, &fields.WriteFieldRequest{
		Entity: panel[0],
		Field:  "targetname",
		Type:   fields.FieldType_FIELD_TYPE_STRING,
		Value:  &fields.FieldValue{Value: &fields.FieldValue_Text{Text: "freeparking"}},
	})
	if found := mustFindByName(t, mapSession, manifest, "go"); len(found) != 0 {
		t.Fatalf("renamed map entity still named go: %v", found)
	}
	if found := mustFindByName(t, mapSession, manifest, "freeparking"); len(found) != 1 || found[0] != panel[0] {
		t.Fatalf("freeparking = %v, want [%d]", found, panel[0])
	}
	if reply := callMethod(mapSession, manifest, "RemoveEntity", &entities.EntityRequest{Entity: panel[0]}); reply.GetError() != "the mod did not create the entity" {
		t.Fatalf("RemoveEntity(map) = %q, want the host's refusal", reply.GetError())
	}
	if found := mustFindByName(t, mapSession, manifest, "freeparking"); len(found) != 1 {
		t.Fatalf("refused RemoveEntity dropped the map entity: %v", found)
	}

	// RemoveEntity drops a spawned entity and does not reuse its handle. A
	// second call reports that the mod did not create it, because the first
	// call forgot it. Kill reports the entity already gone.
	fresh := New(nil)
	first := mustCreate(t, fresh, manifest, &entities.EntityOptions{
		DesignerName: "prop_dynamic",
		KeyValues: []*entities.KeyValue{
			{Key: "targetname", Value: &entities.EntityValue{Value: &entities.EntityValue_Text{Text: "go"}}},
		},
	})
	if !mustAlive(t, fresh, manifest, "RemoveEntity", &entities.EntityRequest{Entity: first}) {
		t.Fatal("RemoveEntity reported the entity already gone")
	}
	if found := mustFindByName(t, fresh, manifest, "go"); len(found) != 0 {
		t.Fatalf("removed entity still found: %v", found)
	}
	if reply := callMethod(fresh, manifest, "RemoveEntity", &entities.EntityRequest{Entity: first}); reply.GetError() != "the mod did not create the entity" {
		t.Fatalf("second RemoveEntity = %q", reply.GetError())
	}
	again := mustCreate(t, fresh, manifest, &entities.EntityOptions{DesignerName: "prop_dynamic"})
	if again == first {
		t.Fatalf("CreateEntity reused handle %d", again)
	}
	if !mustAlive(t, fresh, manifest, "FireInput", &entities.FireInputRequest{Entity: again, Input: "Kill"}) {
		t.Fatal("Kill reported the entity already gone")
	}
	if found := mustFind(t, fresh, manifest, "prop_dynamic"); len(found) != 0 {
		t.Fatalf("killed entity still found: %v", found)
	}
	if mustAlive(t, fresh, manifest, "FireInput", &entities.FireInputRequest{Entity: again, Input: "Kill"}) {
		t.Fatal("Kill on a dead entity reported it alive")
	}
	if mustAlive(t, fresh, manifest, "RemoveEntity", &entities.EntityRequest{Entity: again}) {
		t.Fatal("RemoveEntity after Kill reported the entity still there")
	}
	if reply := callMethod(fresh, manifest, "RemoveEntity", &entities.EntityRequest{Entity: again}); reply.GetError() != "the mod did not create the entity" {
		t.Fatalf("RemoveEntity after it was forgotten = %q", reply.GetError())
	}

	// An input other than Kill leaves the entity, and a refused input does
	// not remove it.
	kept := mustCreate(t, fresh, manifest, &entities.EntityOptions{DesignerName: "prop_dynamic"})
	if !mustAlive(t, fresh, manifest, "FireInput", &entities.FireInputRequest{Entity: kept, Input: "AddCSSClass", Value: &entities.EntityValue{Value: &entities.EntityValue_Text{Text: "Entity_go"}}}) {
		t.Fatal("AddCSSClass reported the entity gone")
	}
	if found := mustFind(t, fresh, manifest, "prop_dynamic"); len(found) != 1 || found[0] != kept {
		t.Fatalf("AddCSSClass dropped the entity: %v", found)
	}
	if reply := callMethod(fresh, manifest, "FireInput", &entities.FireInputRequest{Entity: kept, Input: "AddOutput"}); reply.GetError() == "" {
		t.Fatal("AddOutput was accepted")
	}
	if found := mustFind(t, fresh, manifest, "prop_dynamic"); len(found) != 1 {
		t.Fatalf("refused AddOutput dropped the entity: %v", found)
	}

	// Spawns the host refuses never enter the index.
	if reply := callMethod(w, manifest, "CreateEntity", &entities.EntityOptions{}); reply.GetError() != "an entity needs a designer name" {
		t.Fatalf("empty CreateEntity = %q", reply.GetError())
	}
	if reply := callMethod(w, manifest, "CreateEntity", &entities.EntityOptions{DesignerName: "Point_ServerCommand"}); !strings.Contains(reply.GetError(), "point_servercommand") {
		t.Fatalf("point_servercommand = %q", reply.GetError())
	}
	if reply := callMethod(w, manifest, "CreateEntity", &entities.EntityOptions{
		DesignerName: "prop_dynamic",
		KeyValues:    []*entities.KeyValue{{Key: "vscripts", Value: &entities.EntityValue{Value: &entities.EntityValue_Text{Text: "evil.lua"}}}},
	}); !strings.Contains(reply.GetError(), "vscripts") {
		t.Fatalf("vscripts = %q", reply.GetError())
	}
	if found := mustFind(t, w, manifest, "point_servercommand"); len(found) != 0 {
		t.Fatalf("a refused class was indexed: %v", found)
	}
	nan := math.NaN()
	if reply := callMethod(w, manifest, "CreateEntity", &entities.EntityOptions{
		DesignerName: "prop_dynamic",
		Position:     &geometry.Vec3{X: nan},
	}); reply.GetError() != "entity placement is nonfinite" {
		t.Fatalf("nonfinite placement = %q", reply.GetError())
	}
	if reply := callMethod(w, manifest, "WriteField", &fields.WriteFieldRequest{
		Entity: handle,
		Field:  "m_iszPrivateVScripts",
		Type:   fields.FieldType_FIELD_TYPE_STRING,
		Value:  &fields.FieldValue{Value: &fields.FieldValue_Text{Text: "evil.lua"}},
	}); !strings.Contains(reply.GetError(), "m_iszPrivateVScripts") {
		t.Fatalf("script field = %q", reply.GetError())
	}
	if reply := callMethod(w, manifest, "WriteField", &fields.WriteFieldRequest{Entity: FirstEntity + 99, Field: "m_iHealth", Type: fields.FieldType_FIELD_TYPE_INT32, Value: &fields.FieldValue{Value: &fields.FieldValue_Number{Number: 1}}}); reply.GetError() != "no live entity has that handle" {
		t.Fatalf("stale WriteField = %q", reply.GetError())
	}
}

// TestWorldObjects checks that CreateModel and its siblings return the handles
// of the entities they place, and that the object calls and the entity calls
// see the same ones.
func TestWorldObjects(t *testing.T) {
	w := New(nil)
	manifest := &wasm.Manifest{Slug: "test", Version: "1"}

	model := mustObject(t, w, manifest, "CreateModel", &objectspb.ModelOptions{
		Resource: "models/{addon}/house.vmdl",
		Position: &geometry.Vec3{X: 5, Y: 6, Z: 7},
		Facing:   &geometry.EulerAngles{Yaw: 45},
		Scale:    float32Ptr(2),
	})
	modelEntity := mustObjectEntity(t, w, manifest, model)
	if modelEntity == 0 || modelEntity != model {
		t.Fatalf("ObjectEntity = %d, want the object's number %d", modelEntity, model)
	}
	if found := mustFind(t, w, manifest, "prop_dynamic_override"); len(found) != 1 || found[0] != modelEntity {
		t.Fatalf("model entities = %v, want [%d]", found, modelEntity)
	}
	if path := mustText(t, w, manifest, modelEntity, "m_ModelName"); path != "models/test-1/house.vmdl" {
		t.Fatalf("model path = %q, want models/test-1/house.vmdl", path)
	}
	mustCallOK(t, w, manifest, "MoveObject", &objectspb.MoveObjectRequest{
		Object:   model,
		Position: &geometry.Vec3{X: 8, Y: 9, Z: 10},
	})
	if moved := mustPosition(t, w, manifest, modelEntity); moved.GetPosition().GetX() != 8 || moved.GetPosition().GetZ() != 10 {
		t.Fatalf("moved model = %+v, want 8,9,10", moved.GetPosition())
	}
	if moved := mustPosition(t, w, manifest, modelEntity); moved.GetFacing().GetYaw() != 45 {
		t.Fatalf("MoveObject without facing changed yaw to %v", moved.GetFacing().GetYaw())
	}

	text := mustObject(t, w, manifest, "CreateText", &objectspb.TextOptions{Text: "rent", Position: &geometry.Vec3{Z: 1}})
	if found := mustFind(t, w, manifest, "point_worldtext"); len(found) != 1 || found[0] != text {
		t.Fatalf("text entities = %v, want [%d]", found, text)
	}
	if reply := callMethod(w, manifest, "ObjectEntity", &objectspb.ObjectRequest{Object: text}); reply.GetError() != "the object is text, which has no entity" {
		t.Fatalf("ObjectEntity(text) = %q", reply.GetError())
	}
	mustCallOK(t, w, manifest, "SetText", &objectspb.SetTextRequest{Object: text, Text: "paid"})
	if reply := callMethod(w, manifest, "SetText", &objectspb.SetTextRequest{Object: model, Text: "no"}); reply.GetError() != "the object is not text" {
		t.Fatalf("SetText(model) = %q", reply.GetError())
	}

	particle := mustObject(t, w, manifest, "CreateParticle", &objectspb.ParticleOptions{
		Resource: "particles/test/go-square.vpcf",
		Position: &geometry.Vec3{X: 1},
	})
	if particle == 0 {
		t.Fatal("CreateParticle returned 0")
	}
	if found := mustFind(t, w, manifest, "info_particle_system"); len(found) != 1 {
		t.Fatalf("particles = %v, want 1", found)
	}
	fog := mustObject(t, w, manifest, "CreateFog", &objectspb.FogOptions{Position: &geometry.Vec3{Z: 2}, Strength: 0.4})
	if fog == 0 {
		t.Fatal("CreateFog returned 0")
	}
	if found := mustFind(t, w, manifest, "env_volumetric_fog_volume"); len(found) != 1 {
		t.Fatalf("fog = %v, want 1", found)
	}

	// A bad resource is refused, and removing the model drops its entity.
	// Kill leaves the object's number but not a live entity.
	if reply := callMethod(w, manifest, "CreateModel", &objectspb.ModelOptions{Resource: "scripts/house.vmdl"}); reply.GetError() == "" {
		t.Fatal("CreateModel accepted a resource outside models/")
	}
	if reply := callMethod(w, manifest, "CreateParticle", &objectspb.ParticleOptions{Resource: "particles/../secret.vpcf"}); reply.GetError() == "" {
		t.Fatal("CreateParticle accepted a path with ..")
	}
	mustCallOK(t, w, manifest, "RemoveObject", &objectspb.ObjectRequest{Object: model})
	if found := mustFind(t, w, manifest, "prop_dynamic_override"); len(found) != 0 {
		t.Fatalf("RemoveObject left the model entity: %v", found)
	}
	if reply := callMethod(w, manifest, "ObjectEntity", &objectspb.ObjectRequest{Object: model}); reply.GetError() != "no object has that identifier" {
		t.Fatalf("removed object = %q", reply.GetError())
	}
	if !mustAlive(t, w, manifest, "FireInput", &entities.FireInputRequest{Entity: mustObjectEntity(t, w, manifest, particle), Input: "KILL"}) {
		t.Fatal("Kill on a particle entity reported it gone")
	}
	if reply := callMethod(w, manifest, "ObjectEntity", &objectspb.ObjectRequest{Object: particle}); reply.GetError() != "the object is no longer live" {
		t.Fatalf("killed particle = %q", reply.GetError())
	}
}

// TestEntityCallsServeEveryKind moves, hides, shows and removes one entity of
// each kind through the entity calls alone.
func TestEntityCallsServeEveryKind(t *testing.T) {
	// Place one of each.
	w := New(nil)
	manifest := &wasm.Manifest{Slug: "test", Version: "1"}
	unit := &npcs.NpcResponse{}
	mustAnswer(t, w, manifest, "SpawnNpc", &npcs.NpcOptions{ClassName: "npc_trooper"}, unit)
	pickup := &entities.PickupResponse{}
	mustAnswer(t, w, manifest, "CreatePickup", &entities.CreatePickupRequest{}, pickup)
	placed := map[string]uint32{
		"model":    mustObject(t, w, manifest, "CreateModel", &objectspb.ModelOptions{Resource: "models/house.vmdl"}),
		"text":     mustObject(t, w, manifest, "CreateText", &objectspb.TextOptions{Text: "rent"}),
		"particle": mustObject(t, w, manifest, "CreateParticle", &objectspb.ParticleOptions{Resource: "particles/glow.vpcf"}),
		"unit":     unit.GetNpc(),
		"pickup":   pickup.GetPickup(),
		"entity":   mustCreate(t, w, manifest, &entities.EntityOptions{DesignerName: "prop_dynamic"}),
	}

	for kind, handle := range placed {
		// Move it, then turn it in place.
		mustCallOK(t, w, manifest, "MoveEntity", &entities.MoveEntityRequest{Entity: handle, Position: &geometry.Vec3{X: 8}})
		mustCallOK(t, w, manifest, "MoveEntity", &entities.MoveEntityRequest{Entity: handle, Facing: &geometry.EulerAngles{Yaw: 30}})
		if place := mustPosition(t, w, manifest, handle); place.GetPosition().GetX() != 8 || place.GetFacing().GetYaw() != 30 {
			t.Fatalf("%s moved to %+v", kind, place)
		}

		// Hide and show it, for a player the server can hold.
		mustCallOK(t, w, manifest, "SetEntityHidden", &entities.SetEntityHiddenRequest{Entity: handle, Hidden: true})
		mustCallOK(t, w, manifest, "ShowEntityOnlyTo", &entities.ShowEntityOnlyToRequest{Entity: handle, Players: []int32{0}})
		mustCallOK(t, w, manifest, "ShowEntityToAll", &entities.EntityRequest{Entity: handle})
		if reply := callMethod(w, manifest, "ShowEntityOnlyTo", &entities.ShowEntityOnlyToRequest{Entity: handle, Players: []int32{64}}); reply.GetError() != "player slot out of range" {
			t.Fatalf("%s shown to slot 64 = %q", kind, reply.GetError())
		}

		// Remove it once.
		if !mustAlive(t, w, manifest, "RemoveEntity", &entities.EntityRequest{Entity: handle}) {
			t.Fatalf("%s was gone before its removal", kind)
		}
		if reply := callMethod(w, manifest, "SetEntityHidden", &entities.SetEntityHiddenRequest{Entity: handle}); reply.GetError() != "the mod did not create the entity" {
			t.Fatalf("removed %s hidden = %q", kind, reply.GetError())
		}
		if reply := callMethod(w, manifest, "MoveEntity", &entities.MoveEntityRequest{Entity: handle}); reply.GetError() != "no live entity has that handle" {
			t.Fatalf("removed %s moved = %q", kind, reply.GetError())
		}
	}
}

// TestModWorlds checks that each mod owns what it placed, as the host's
// per-mod world does: another mod cannot remove it, a reload takes the old
// instance's world out of the index, and a failed reload puts it back.
func TestModWorlds(t *testing.T) {
	w := New(nil)
	board := &wasm.Manifest{Slug: "board", Version: "1"}
	hud := &wasm.Manifest{Slug: "hud", Version: "1"}
	named := func(name string) []*entities.KeyValue {
		return []*entities.KeyValue{{Key: "targetname", Value: &entities.EntityValue{Value: &entities.EntityValue_Text{Text: name}}}}
	}

	// Each mod creates an entity and a model.
	tile := mustCreate(t, w, board, &entities.EntityOptions{DesignerName: "prop_dynamic", KeyValues: named("tile")})
	mustCreate(t, w, hud, &entities.EntityOptions{DesignerName: "prop_dynamic", KeyValues: named("marker")})
	house := mustObject(t, w, board, "CreateModel", &objectspb.ModelOptions{Resource: "models/house.vmdl"})
	mustObject(t, w, hud, "CreateModel", &objectspb.ModelOptions{Resource: "models/lamp.vmdl"})
	houseEntity := mustObjectEntity(t, w, board, house)

	// Every mod finds every entity, but only its creator removes one.
	if found := mustFindByName(t, w, hud, "tile"); len(found) != 1 || found[0] != tile {
		t.Fatalf("hud FindEntitiesByName(tile) = %v, want [%d]", found, tile)
	}
	request := &entities.EntityRequest{Entity: tile}
	if reply := callMethod(w, hud, "RemoveEntity", request); reply.GetError() != "the mod did not create the entity" {
		t.Fatalf("hud RemoveEntity(board's tile) = %q, want a refusal", reply.GetError())
	}

	// A reload takes board's entities and object entities out; hud's stay.
	taken := w.Take("board")
	if found := mustFindByName(t, w, hud, "tile"); len(found) != 0 {
		t.Fatalf("after take, FindEntitiesByName(tile) = %v, want none", found)
	}
	if found := mustFind(t, w, hud, "prop_dynamic_override"); len(found) != 1 {
		t.Fatalf("after take, FindEntities(prop_dynamic_override) = %v, want hud's lamp only", found)
	}
	if reply := callMethod(w, board, "ObjectEntity", &objectspb.ObjectRequest{Object: house}); reply.GetError() != "no object has that identifier" {
		t.Fatalf("after take, ObjectEntity(house) = %q, want no such object", reply.GetError())
	}
	if found := mustFindByName(t, w, hud, "marker"); len(found) != 1 {
		t.Fatalf("after take, FindEntitiesByName(marker) = %v, want hud's marker", found)
	}

	// The new instance places its own model. When it fails, its own world goes
	// and the old one comes back whole.
	if fresh := mustObject(t, w, board, "CreateModel", &objectspb.ModelOptions{Resource: "models/house.vmdl"}); fresh == house {
		t.Fatalf("reloaded CreateModel = %d, the old instance's handle", fresh)
	}
	w.Take("board")
	w.Restore(taken)
	if found := mustFindByName(t, w, hud, "tile"); len(found) != 1 || found[0] != tile {
		t.Fatalf("after restore, FindEntitiesByName(tile) = %v, want [%d]", found, tile)
	}
	if got := mustObjectEntity(t, w, board, house); got != houseEntity {
		t.Fatalf("after restore, ObjectEntity(house) = %d, want %d", got, houseEntity)
	}
	if found := mustFind(t, w, hud, "prop_dynamic_override"); len(found) != 2 {
		t.Fatalf("after restore, FindEntities(prop_dynamic_override) = %v, want house and lamp", found)
	}
	if !mustAlive(t, w, board, "RemoveEntity", request) {
		t.Fatal("after restore, board's RemoveEntity(tile) found it gone")
	}

	// A placement past float32's range is refused, as the host places in
	// float32.
	far := &entities.EntityOptions{DesignerName: "prop_dynamic", Position: &geometry.Vec3{X: 1e39}}
	if reply := callMethod(w, board, "CreateEntity", far); reply.GetError() != "entity placement is nonfinite" {
		t.Fatalf("CreateEntity at 1e39 = %q, want nonfinite", reply.GetError())
	}
}

// mustAnswer makes one call and decodes its response.
func mustAnswer(t *testing.T, w *World, manifest *wasm.Manifest, method string, request hostcall.Message, response hostcall.Message) {
	t.Helper()
	reply := callMethod(w, manifest, method, request)
	if reply.GetError() != "" {
		t.Fatalf("%s: %s", method, reply.GetError())
	}
	if err := response.UnmarshalVT(reply.GetResponse()); err != nil {
		t.Fatal(err)
	}
}

func mustCreate(t *testing.T, w *World, manifest *wasm.Manifest, options *entities.EntityOptions) uint32 {
	t.Helper()
	reply := callMethod(w, manifest, "CreateEntity", options)
	if reply.GetError() != "" {
		t.Fatal(reply.GetError())
	}
	response := &entities.EntityResponse{}
	if err := response.UnmarshalVT(reply.GetResponse()); err != nil {
		t.Fatal(err)
	}
	if response.GetEntity() == 0 {
		t.Fatal("CreateEntity returned handle 0")
	}
	return response.GetEntity()
}

func mustWrite(t *testing.T, w *World, manifest *wasm.Manifest, request *fields.WriteFieldRequest) {
	t.Helper()
	mustCallOK(t, w, manifest, "WriteField", request)
}

func mustWriteList(t *testing.T, w *World, manifest *wasm.Manifest, request *fields.WriteFieldListRequest) {
	t.Helper()
	mustCallOK(t, w, manifest, "WriteFieldList", request)
}

func mustText(t *testing.T, w *World, manifest *wasm.Manifest, handle uint32, field string) string {
	t.Helper()
	request, _ := (&fields.ReadFieldRequest{
		Entity:    handle,
		ClassName: "CBaseEntity",
		Field:     field,
		Type:      fields.FieldType_FIELD_TYPE_STRING,
	}).MarshalVT()
	reply := w.Answer(manifest, &wasm.Call{Method: "ReadField", Request: request})
	if reply.GetError() != "" {
		t.Fatal(reply.GetError())
	}
	response := &fields.FieldResponse{}
	if err := response.UnmarshalVT(reply.GetResponse()); err != nil {
		t.Fatal(err)
	}
	return response.GetValue().GetText()
}

func mustList(t *testing.T, w *World, manifest *wasm.Manifest, handle uint32, field string, kind fields.FieldType) []*fields.FieldValue {
	t.Helper()
	reply := callMethod(w, manifest, "ReadFieldList", &fields.ReadFieldRequest{
		Entity: handle, ClassName: "CInfoOffscreenPanoramaTexture", Field: field, Type: kind,
	})
	if reply.GetError() != "" {
		t.Fatal(reply.GetError())
	}
	response := &fields.FieldListResponse{}
	if err := response.UnmarshalVT(reply.GetResponse()); err != nil {
		t.Fatal(err)
	}
	return response.GetValues()
}

func mustAlive(t *testing.T, w *World, manifest *wasm.Manifest, method string, request hostcall.Message) bool {
	t.Helper()
	reply := callMethod(w, manifest, method, request)
	if reply.GetError() != "" {
		t.Fatal(reply.GetError())
	}
	response := &entities.AliveResponse{}
	if err := response.UnmarshalVT(reply.GetResponse()); err != nil {
		t.Fatal(err)
	}
	return response.GetAlive()
}

func mustObject(t *testing.T, w *World, manifest *wasm.Manifest, method string, request hostcall.Message) uint32 {
	t.Helper()
	reply := callMethod(w, manifest, method, request)
	if reply.GetError() != "" {
		t.Fatal(reply.GetError())
	}
	response := &objectspb.ObjectResponse{}
	if err := response.UnmarshalVT(reply.GetResponse()); err != nil {
		t.Fatal(err)
	}
	if response.GetObject() == 0 {
		t.Fatalf("%s returned object 0", method)
	}
	return response.GetObject()
}

func mustObjectEntity(t *testing.T, w *World, manifest *wasm.Manifest, object uint32) uint32 {
	t.Helper()
	reply := callMethod(w, manifest, "ObjectEntity", &objectspb.ObjectRequest{Object: object})
	if reply.GetError() != "" {
		t.Fatal(reply.GetError())
	}
	response := &entities.EntityResponse{}
	if err := response.UnmarshalVT(reply.GetResponse()); err != nil {
		t.Fatal(err)
	}
	return response.GetEntity()
}

func mustCallOK(t *testing.T, w *World, manifest *wasm.Manifest, method string, request hostcall.Message) {
	t.Helper()
	if reply := callMethod(w, manifest, method, request); reply.GetError() != "" {
		t.Fatal(reply.GetError())
	}
}

func callMethod(w *World, manifest *wasm.Manifest, method string, request hostcall.Message) *wasm.Reply {
	payload, _ := request.MarshalVT()
	return w.Answer(manifest, &wasm.Call{Method: method, Request: payload})
}

func float32Ptr(v float32) *float32 { return &v }

func mustFindByName(t *testing.T, w *World, manifest *wasm.Manifest, name string) []uint32 {
	t.Helper()
	request, _ := (&entities.FindEntitiesByNameRequest{Name: name}).MarshalVT()
	return mustEntities(t, w.Answer(manifest, &wasm.Call{Method: "FindEntitiesByName", Request: request}))
}

func mustFind(t *testing.T, w *World, manifest *wasm.Manifest, class string) []uint32 {
	t.Helper()
	request, _ := (&entities.FindEntitiesRequest{ClassName: class}).MarshalVT()
	return mustEntities(t, w.Answer(manifest, &wasm.Call{Method: "FindEntities", Request: request}))
}

func mustEntities(t *testing.T, reply *wasm.Reply) []uint32 {
	t.Helper()
	if err := reply.GetError(); err != "" {
		t.Fatal(err)
	}
	response := &entities.EntitiesResponse{}
	if err := response.UnmarshalVT(reply.GetResponse()); err != nil {
		t.Fatal(err)
	}
	return response.GetEntities()
}

func mustPosition(t *testing.T, w *World, manifest *wasm.Manifest, handle uint32) *entities.EntityPlacement {
	t.Helper()
	request, _ := (&entities.EntityRequest{Entity: handle}).MarshalVT()
	reply := w.Answer(manifest, &wasm.Call{Method: "EntityPosition", Request: request})
	if err := reply.GetError(); err != "" {
		t.Fatal(err)
	}
	response := &entities.EntityPositionResponse{}
	if err := response.UnmarshalVT(reply.GetResponse()); err != nil {
		t.Fatal(err)
	}
	if response.GetPlacement() == nil {
		t.Fatal("EntityPosition returned no placement")
	}
	return response.GetPlacement()
}

func mustName(t *testing.T, w *World, manifest *wasm.Manifest, handle uint32) string {
	t.Helper()
	request, _ := (&entities.EntityRequest{Entity: handle}).MarshalVT()
	reply := w.Answer(manifest, &wasm.Call{Method: "EntityName", Request: request})
	if err := reply.GetError(); err != "" {
		t.Fatal(err)
	}
	response := &entities.EntityNameResponse{}
	if err := response.UnmarshalVT(reply.GetResponse()); err != nil {
		t.Fatal(err)
	}
	return response.GetName()
}

func mustClass(t *testing.T, w *World, manifest *wasm.Manifest, handle uint32) string {
	t.Helper()
	request, _ := (&entities.EntityRequest{Entity: handle}).MarshalVT()
	reply := w.Answer(manifest, &wasm.Call{Method: "EntityClass", Request: request})
	if err := reply.GetError(); err != "" {
		t.Fatal(err)
	}
	response := &entities.EntityClassResponse{}
	if err := response.UnmarshalVT(reply.GetResponse()); err != nil {
		t.Fatal(err)
	}
	return response.GetName().GetDesignerName()
}

func mustFloat(t *testing.T, w *World, manifest *wasm.Manifest, handle uint32, field string) float64 {
	t.Helper()
	request, _ := (&fields.ReadFieldRequest{
		Entity:    handle,
		ClassName: "CPointClientUIWorldPanel",
		Field:     field,
		Type:      fields.FieldType_FIELD_TYPE_FLOAT32,
	}).MarshalVT()
	reply := w.Answer(manifest, &wasm.Call{Method: "ReadField", Request: request})
	if err := reply.GetError(); err != "" {
		t.Fatal(err)
	}
	response := &fields.FieldResponse{}
	if err := response.UnmarshalVT(reply.GetResponse()); err != nil {
		t.Fatal(err)
	}
	if response.GetValue() == nil {
		t.Fatalf("ReadField(%s) returned no value", field)
	}
	return response.GetValue().GetNumber()
}
