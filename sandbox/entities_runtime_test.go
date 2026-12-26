package sandbox

import (
	"math"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paralin/modlock/src/geometry"
	"github.com/paralin/modlock/src/wasm"
	"github.com/paralin/modlock/src/wasm/entities"
	"github.com/paralin/modlock/src/wasm/fields"
	"github.com/paralin/modlock/src/wasm/npcs"
	objectspb "github.com/paralin/modlock/src/wasm/objects"
)

// TestRuntimeEntities creates entities the way a mod does and reads them
// back through the sandbox's own calls: find, position, fields, rename,
// lists, remove and Kill.
func TestRuntimeEntities(t *testing.T) {
	s := newSandbox(Config{})
	build := &Build{Manifest: &wasm.Manifest{Slug: "monopolis", Version: "1", ContentAddon: "monopolis_addon"}}

	// A spawned prop takes the first map handle and is found by the name and
	// class it was given. The prefab prefix is dropped, as the game drops it.
	handle := mustCreate(t, s, build, &entities.EntityOptions{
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
	if handle != firstMapEntity {
		t.Fatalf("CreateEntity handle = %d, want %d", handle, firstMapEntity)
	}
	if found := mustFindByName(t, s, build, "go"); len(found) != 1 || found[0] != handle {
		t.Fatalf("FindEntitiesByName(go) = %v, want [%d]", found, handle)
	}
	if found := mustFindByName(t, s, build, "[PR#]go"); len(found) != 0 {
		t.Fatalf("FindEntitiesByName([PR#]go) = %v, want none", found)
	}
	if found := mustFind(t, s, build, "prop_dynamic"); len(found) != 1 || found[0] != handle {
		t.Fatalf("FindEntities(prop_dynamic) = %v, want [%d]", found, handle)
	}
	place := mustPosition(t, s, build, handle)
	if place.GetPosition().GetX() != 10 || place.GetPosition().GetY() != 20 || place.GetPosition().GetZ() != 0.5 {
		t.Fatalf("position = %+v, want 10,20,0.5", place.GetPosition())
	}
	if place.GetFacing().GetYaw() != 90 {
		t.Fatalf("yaw = %v, want 90", place.GetFacing().GetYaw())
	}
	if name := mustName(t, s, build, handle); name != "go" {
		t.Fatalf("EntityName = %q, want go", name)
	}
	if class := mustClass(t, s, build, handle); class != "prop_dynamic" {
		t.Fatalf("EntityClass = %q, want prop_dynamic", class)
	}
	if model := mustText(t, s, build, handle, "m_ModelName"); model != "models/monopolis_addon/tile_card_200x200.vmdl" {
		t.Fatalf("m_ModelName = %q, want the addon expanded", model)
	}
	if health := mustFloat(t, s, build, handle, "m_iHealth"); health != 40 {
		t.Fatalf("m_iHealth = %v, want 40", health)
	}
	if team := mustFloat(t, s, build, handle, "m_iTeamNum"); team != 4 {
		t.Fatalf("m_iTeamNum = %v, want 4", team)
	}

	// A second entity with the same name is listed after the first, and an
	// unnamed one is not found by the empty name.
	other := mustCreate(t, s, build, &entities.EntityOptions{
		DesignerName: "prop_dynamic",
		KeyValues: []*entities.KeyValue{
			{Key: "targetname", Value: &entities.EntityValue{Value: &entities.EntityValue_Text{Text: "go"}}},
		},
	})
	if other == handle || other == 0 {
		t.Fatalf("second handle = %d, want a new non-zero handle", other)
	}
	if found := mustFindByName(t, s, build, "go"); len(found) != 2 || found[0] != handle || found[1] != other {
		t.Fatalf("FindEntitiesByName(go) = %v, want [%d %d]", found, handle, other)
	}
	unnamed := mustCreate(t, s, build, &entities.EntityOptions{DesignerName: "logic_relay"})
	if found := mustFindByName(t, s, build, ""); len(found) != 0 {
		t.Fatalf("FindEntitiesByName(empty) = %v, want none", found)
	}
	if found := mustFind(t, s, build, "logic_relay"); len(found) != 1 || found[0] != unnamed {
		t.Fatalf("FindEntities(logic_relay) = %v, want [%d]", found, unnamed)
	}

	// Renaming re-indexes. The old name loses this entity and keeps the other.
	mustWrite(t, s, build, &fields.WriteFieldRequest{
		Entity:    handle,
		ClassName: "CBaseEntity",
		Field:     "m_iName",
		Type:      fields.FieldType_FIELD_TYPE_STRING,
		Value:     &fields.FieldValue{Value: &fields.FieldValue_Text{Text: "[PR#]jail"}},
	})
	if found := mustFindByName(t, s, build, "go"); len(found) != 1 || found[0] != other {
		t.Fatalf("after rename, go = %v, want [%d]", found, other)
	}
	if found := mustFindByName(t, s, build, "jail"); len(found) != 1 || found[0] != handle {
		t.Fatalf("after rename, jail = %v, want [%d]", found, handle)
	}
	if name := mustName(t, s, build, handle); name != "jail" {
		t.Fatalf("renamed EntityName = %q, want jail", name)
	}

	// A placement write moves the entity, and a list round-trips.
	mustWrite(t, s, build, &fields.WriteFieldRequest{
		Entity: handle,
		Field:  "origin",
		Type:   fields.FieldType_FIELD_TYPE_VECTOR,
		Value:  &fields.FieldValue{Value: &fields.FieldValue_Vector{Vector: &geometry.Vec3{X: 1, Y: 2, Z: 3}}},
	})
	if moved := mustPosition(t, s, build, handle); moved.GetPosition().GetX() != 1 || moved.GetPosition().GetZ() != 3 {
		t.Fatalf("origin write position = %+v, want 1,2,3", moved.GetPosition())
	}
	pano := mustCreate(t, s, build, &entities.EntityOptions{DesignerName: "info_offscreen_panorama_texture", KeyValues: []*entities.KeyValue{
		{Key: "targetname", Value: &entities.EntityValue{Value: &entities.EntityValue_Text{Text: "pano_go"}}},
	}})
	mustWriteList(t, s, build, &fields.WriteFieldListRequest{
		Entity:    pano,
		ClassName: "CInfoOffscreenPanoramaTexture",
		Field:     "m_TargetEntities",
		Type:      fields.FieldType_FIELD_TYPE_HANDLE,
		Values:    []*fields.FieldValue{{Value: &fields.FieldValue_Number{Number: float64(handle)}}},
	})
	got := mustList(t, s, build, pano, "m_TargetEntities", fields.FieldType_FIELD_TYPE_HANDLE)
	if len(got) != 1 || got[0].GetNumber() != float64(handle) {
		t.Fatalf("m_TargetEntities = %v, want [%d]", got, handle)
	}
	mustWrite(t, s, build, &fields.WriteFieldRequest{
		Entity:    pano,
		ClassName: "CInfoOffscreenPanoramaTexture",
		Field:     "m_szLayoutFileName",
		Type:      fields.FieldType_FIELD_TYPE_STRING,
		Value:     &fields.FieldValue{Value: &fields.FieldValue_Text{Text: "file://{resources}/layout/{addon}/panel.xml"}},
	})
	if layout := mustText(t, s, build, pano, "m_szLayoutFileName"); layout != "file://{resources}/layout/monopolis_addon/panel.xml" {
		t.Fatalf("layout = %q, want the addon expanded", layout)
	}

	// A map entity accepts the same field writes, and RemoveEntity leaves it
	// alone. The fixture's go is the panel, not the spawned prop.
	idx, err := loadEntityFixture(filepath.Join("testdata", entityFixtureFile))
	if err != nil {
		t.Fatal(err)
	}
	mapSession := newSandbox(Config{})
	mapSession.entities = idx
	panel := mustFindByName(t, mapSession, build, "go")
	if len(panel) != 1 {
		t.Fatalf("fixture go = %v, want 1", panel)
	}
	mustWrite(t, mapSession, build, &fields.WriteFieldRequest{
		Entity: panel[0],
		Field:  "m_flWidth",
		Type:   fields.FieldType_FIELD_TYPE_FLOAT32,
		Value:  &fields.FieldValue{Value: &fields.FieldValue_Number{Number: 64}},
	})
	if width := mustFloat(t, mapSession, build, panel[0], "width"); width != 64 {
		t.Fatalf("map width = %v, want 64", width)
	}
	mustWrite(t, mapSession, build, &fields.WriteFieldRequest{
		Entity: panel[0],
		Field:  "targetname",
		Type:   fields.FieldType_FIELD_TYPE_STRING,
		Value:  &fields.FieldValue{Value: &fields.FieldValue_Text{Text: "freeparking"}},
	})
	if found := mustFindByName(t, mapSession, build, "go"); len(found) != 0 {
		t.Fatalf("renamed map entity still named go: %v", found)
	}
	if found := mustFindByName(t, mapSession, build, "freeparking"); len(found) != 1 || found[0] != panel[0] {
		t.Fatalf("freeparking = %v, want [%d]", found, panel[0])
	}
	if reply := callMethod(mapSession, build, "RemoveEntity", &entities.EntityRequest{Entity: panel[0]}); reply.GetError() != "the mod did not create the entity" {
		t.Fatalf("RemoveEntity(map) = %q, want the host's refusal", reply.GetError())
	}
	if found := mustFindByName(t, mapSession, build, "freeparking"); len(found) != 1 {
		t.Fatalf("refused RemoveEntity dropped the map entity: %v", found)
	}

	// RemoveEntity drops a spawned entity and does not reuse its handle. A
	// second call reports that the mod did not create it, because the first
	// call forgot it. Kill reports the entity already gone.
	fresh := newSandbox(Config{})
	first := mustCreate(t, fresh, build, &entities.EntityOptions{
		DesignerName: "prop_dynamic",
		KeyValues: []*entities.KeyValue{
			{Key: "targetname", Value: &entities.EntityValue{Value: &entities.EntityValue_Text{Text: "go"}}},
		},
	})
	if !mustAlive(t, fresh, build, "RemoveEntity", &entities.EntityRequest{Entity: first}) {
		t.Fatal("RemoveEntity reported the entity already gone")
	}
	if found := mustFindByName(t, fresh, build, "go"); len(found) != 0 {
		t.Fatalf("removed entity still found: %v", found)
	}
	if reply := callMethod(fresh, build, "RemoveEntity", &entities.EntityRequest{Entity: first}); reply.GetError() != "the mod did not create the entity" {
		t.Fatalf("second RemoveEntity = %q", reply.GetError())
	}
	again := mustCreate(t, fresh, build, &entities.EntityOptions{DesignerName: "prop_dynamic"})
	if again == first {
		t.Fatalf("CreateEntity reused handle %d", again)
	}
	if !mustAlive(t, fresh, build, "FireInput", &entities.FireInputRequest{Entity: again, Input: "Kill"}) {
		t.Fatal("Kill reported the entity already gone")
	}
	if found := mustFind(t, fresh, build, "prop_dynamic"); len(found) != 0 {
		t.Fatalf("killed entity still found: %v", found)
	}
	if mustAlive(t, fresh, build, "FireInput", &entities.FireInputRequest{Entity: again, Input: "Kill"}) {
		t.Fatal("Kill on a dead entity reported it alive")
	}
	if mustAlive(t, fresh, build, "RemoveEntity", &entities.EntityRequest{Entity: again}) {
		t.Fatal("RemoveEntity after Kill reported the entity still there")
	}
	if reply := callMethod(fresh, build, "RemoveEntity", &entities.EntityRequest{Entity: again}); reply.GetError() != "the mod did not create the entity" {
		t.Fatalf("RemoveEntity after it was forgotten = %q", reply.GetError())
	}

	// An input other than Kill leaves the entity, and a refused input does
	// not remove it.
	kept := mustCreate(t, fresh, build, &entities.EntityOptions{DesignerName: "prop_dynamic"})
	if !mustAlive(t, fresh, build, "FireInput", &entities.FireInputRequest{Entity: kept, Input: "AddCSSClass", Value: &entities.EntityValue{Value: &entities.EntityValue_Text{Text: "Entity_go"}}}) {
		t.Fatal("AddCSSClass reported the entity gone")
	}
	if found := mustFind(t, fresh, build, "prop_dynamic"); len(found) != 1 || found[0] != kept {
		t.Fatalf("AddCSSClass dropped the entity: %v", found)
	}
	if reply := callMethod(fresh, build, "FireInput", &entities.FireInputRequest{Entity: kept, Input: "AddOutput"}); reply.GetError() == "" {
		t.Fatal("AddOutput was accepted")
	}
	if found := mustFind(t, fresh, build, "prop_dynamic"); len(found) != 1 {
		t.Fatalf("refused AddOutput dropped the entity: %v", found)
	}

	// Spawns the host refuses never enter the index.
	if reply := callMethod(s, build, "CreateEntity", &entities.EntityOptions{}); reply.GetError() != "an entity needs a designer name" {
		t.Fatalf("empty CreateEntity = %q", reply.GetError())
	}
	if reply := callMethod(s, build, "CreateEntity", &entities.EntityOptions{DesignerName: "Point_ServerCommand"}); !strings.Contains(reply.GetError(), "point_servercommand") {
		t.Fatalf("point_servercommand = %q", reply.GetError())
	}
	if reply := callMethod(s, build, "CreateEntity", &entities.EntityOptions{
		DesignerName: "prop_dynamic",
		KeyValues:    []*entities.KeyValue{{Key: "vscripts", Value: &entities.EntityValue{Value: &entities.EntityValue_Text{Text: "evil.lua"}}}},
	}); !strings.Contains(reply.GetError(), "vscripts") {
		t.Fatalf("vscripts = %q", reply.GetError())
	}
	if found := mustFind(t, s, build, "point_servercommand"); len(found) != 0 {
		t.Fatalf("a refused class was indexed: %v", found)
	}
	for _, x := range []float64{math.NaN(), 1e39} {
		if reply := callMethod(s, build, "CreateEntity", &entities.EntityOptions{
			DesignerName: "prop_dynamic",
			Position:     &geometry.Vec3{X: x},
		}); reply.GetError() != "entity placement is nonfinite" {
			t.Fatalf("nonfinite placement %v = %q", x, reply.GetError())
		}
	}
	if reply := callMethod(s, build, "WriteField", &fields.WriteFieldRequest{
		Entity: handle,
		Field:  "m_iszPrivateVScripts",
		Type:   fields.FieldType_FIELD_TYPE_STRING,
		Value:  &fields.FieldValue{Value: &fields.FieldValue_Text{Text: "evil.lua"}},
	}); !strings.Contains(reply.GetError(), "m_iszPrivateVScripts") {
		t.Fatalf("script field = %q", reply.GetError())
	}
	if reply := callMethod(s, build, "WriteField", &fields.WriteFieldRequest{Entity: firstMapEntity + 99, Field: "m_iHealth", Type: fields.FieldType_FIELD_TYPE_INT32, Value: &fields.FieldValue{Value: &fields.FieldValue_Number{Number: 1}}}); reply.GetError() != "no live entity has that handle" {
		t.Fatalf("stale WriteField = %q", reply.GetError())
	}
}

// TestWorldObjects checks that CreateModel and its siblings return the handles
// of the entities they place, and that the object calls and the entity calls
// see the same ones.
func TestWorldObjects(t *testing.T) {
	s := newSandbox(Config{})
	build := &Build{Manifest: &wasm.Manifest{Slug: "test", Version: "1"}}

	model := mustObject(t, s, build, "CreateModel", &objectspb.ModelOptions{
		Resource: "models/{addon}/house.vmdl",
		Position: &geometry.Vec3{X: 5, Y: 6, Z: 7},
		Facing:   &geometry.EulerAngles{Yaw: 45},
		Scale:    float32Ptr(2),
	})
	modelEntity := mustObjectEntity(t, s, build, model)
	if modelEntity == 0 || modelEntity != model {
		t.Fatalf("ObjectEntity = %d, want the object's number %d", modelEntity, model)
	}
	if found := mustFind(t, s, build, "prop_dynamic_override"); len(found) != 1 || found[0] != modelEntity {
		t.Fatalf("model entities = %v, want [%d]", found, modelEntity)
	}
	if path := mustText(t, s, build, modelEntity, "m_ModelName"); path != "models/test-1/house.vmdl" {
		t.Fatalf("model path = %q, want models/test-1/house.vmdl", path)
	}
	mustCallOK(t, s, build, "MoveObject", &objectspb.MoveObjectRequest{
		Object:   model,
		Position: &geometry.Vec3{X: 8, Y: 9, Z: 10},
	})
	if moved := mustPosition(t, s, build, modelEntity); moved.GetPosition().GetX() != 8 || moved.GetPosition().GetZ() != 10 {
		t.Fatalf("moved model = %+v, want 8,9,10", moved.GetPosition())
	}
	if moved := mustPosition(t, s, build, modelEntity); moved.GetFacing().GetYaw() != 45 {
		t.Fatalf("MoveObject without facing changed yaw to %v", moved.GetFacing().GetYaw())
	}

	text := mustObject(t, s, build, "CreateText", &objectspb.TextOptions{Text: "rent", Position: &geometry.Vec3{Z: 1}})
	if found := mustFind(t, s, build, "point_worldtext"); len(found) != 1 || found[0] != text {
		t.Fatalf("text entities = %v, want [%d]", found, text)
	}
	if reply := callMethod(s, build, "ObjectEntity", &objectspb.ObjectRequest{Object: text}); reply.GetError() != "the object is text, which has no entity" {
		t.Fatalf("ObjectEntity(text) = %q", reply.GetError())
	}
	mustCallOK(t, s, build, "SetText", &objectspb.SetTextRequest{Object: text, Text: "paid"})
	if reply := callMethod(s, build, "SetText", &objectspb.SetTextRequest{Object: model, Text: "no"}); reply.GetError() != "the object is not text" {
		t.Fatalf("SetText(model) = %q", reply.GetError())
	}

	particle := mustObject(t, s, build, "CreateParticle", &objectspb.ParticleOptions{
		Resource: "particles/test/go-square.vpcf",
		Position: &geometry.Vec3{X: 1},
	})
	if particle == 0 {
		t.Fatal("CreateParticle returned 0")
	}
	if found := mustFind(t, s, build, "info_particle_system"); len(found) != 1 {
		t.Fatalf("particles = %v, want 1", found)
	}
	fog := mustObject(t, s, build, "CreateFog", &objectspb.FogOptions{Position: &geometry.Vec3{Z: 2}, Strength: 0.4})
	if fog == 0 {
		t.Fatal("CreateFog returned 0")
	}
	if found := mustFind(t, s, build, "env_volumetric_fog_volume"); len(found) != 1 {
		t.Fatalf("fog = %v, want 1", found)
	}

	// A bad resource is refused, and removing the model drops its entity.
	// Kill leaves the object's number but not a live entity.
	if reply := callMethod(s, build, "CreateModel", &objectspb.ModelOptions{Resource: "scripts/house.vmdl"}); reply.GetError() == "" {
		t.Fatal("CreateModel accepted a resource outside models/")
	}
	if reply := callMethod(s, build, "CreateParticle", &objectspb.ParticleOptions{Resource: "particles/../secret.vpcf"}); reply.GetError() == "" {
		t.Fatal("CreateParticle accepted a path with ..")
	}
	mustCallOK(t, s, build, "RemoveObject", &objectspb.ObjectRequest{Object: model})
	if found := mustFind(t, s, build, "prop_dynamic_override"); len(found) != 0 {
		t.Fatalf("RemoveObject left the model entity: %v", found)
	}
	if reply := callMethod(s, build, "ObjectEntity", &objectspb.ObjectRequest{Object: model}); reply.GetError() != "no object has that identifier" {
		t.Fatalf("removed object = %q", reply.GetError())
	}
	if !mustAlive(t, s, build, "FireInput", &entities.FireInputRequest{Entity: mustObjectEntity(t, s, build, particle), Input: "KILL"}) {
		t.Fatal("Kill on a particle entity reported it gone")
	}
	if reply := callMethod(s, build, "ObjectEntity", &objectspb.ObjectRequest{Object: particle}); reply.GetError() != "the object is no longer live" {
		t.Fatalf("killed particle = %q", reply.GetError())
	}
}

// TestObjectVisibility hides an object from players and shows it again, but
// refuses an entity that is not an object and a slot the server cannot hold.
func TestObjectVisibility(t *testing.T) {
	// Hide and show a model.
	s := newSandbox(Config{})
	build := &Build{Manifest: &wasm.Manifest{Slug: "test", Version: "1"}}
	model := mustObject(t, s, build, "CreateModel", &objectspb.ModelOptions{Resource: "models/house.vmdl"})
	mustCallOK(t, s, build, "SetObjectHidden", &objectspb.SetObjectHiddenRequest{Object: model, Hidden: true})
	mustCallOK(t, s, build, "ShowObjectOnlyTo", &objectspb.ShowObjectOnlyToRequest{Object: model, Players: []int32{0}})
	mustCallOK(t, s, build, "ShowObjectToAll", &objectspb.ObjectRequest{Object: model})

	// Refuse a slot past the server's, and an entity from CreateEntity.
	if reply := callMethod(s, build, "ShowObjectOnlyTo", &objectspb.ShowObjectOnlyToRequest{Object: model, Players: []int32{64}}); reply.GetError() != "player slot out of range" {
		t.Fatalf("shown to slot 64 = %q", reply.GetError())
	}
	prop := mustCreate(t, s, build, &entities.EntityOptions{DesignerName: "prop_dynamic"})
	if reply := callMethod(s, build, "SetObjectHidden", &objectspb.SetObjectHiddenRequest{Object: prop, Hidden: true}); reply.GetError() != "no object has that identifier" {
		t.Fatalf("an entity hidden as an object = %q", reply.GetError())
	}
}

// TestUnitsAndPickups moves a unit and looks for a pickup, and both calls say
// when the mod has removed what they name.
func TestUnitsAndPickups(t *testing.T) {
	// Move a unit, then remove it.
	s := newSandbox(Config{})
	build := &Build{Manifest: &wasm.Manifest{Slug: "test", Version: "1"}}
	unit := &npcs.NpcResponse{}
	mustAnswer(t, s, build, "SpawnNpc", &npcs.NpcOptions{ClassName: "npc_trooper"}, unit)
	move := &npcs.MoveNpcRequest{Npc: unit.GetNpc(), Position: &geometry.Vec3{X: 4}}
	if !mustAlive(t, s, build, "MoveNpc", move) {
		t.Fatal("a spawned unit was gone")
	}
	if place := mustPosition(t, s, build, unit.GetNpc()); place.GetPosition().GetX() != 4 {
		t.Fatalf("the unit moved to %+v, want x 4", place.GetPosition())
	}
	if !mustAlive(t, s, build, "RemoveNpc", &npcs.NpcRequest{Npc: unit.GetNpc()}) || mustAlive(t, s, build, "MoveNpc", move) {
		t.Fatal("a removed unit was still there")
	}

	// Look for a pickup of the urn's own class, before and after its removal.
	pickup := &entities.PickupResponse{}
	mustAnswer(t, s, build, "CreatePickup", &entities.CreatePickupRequest{Kind: entities.PickupKind_PICKUP_KIND_URN}, pickup)
	if class := mustClass(t, s, build, pickup.GetPickup()); class != "citadel_item_pickup_idol" {
		t.Fatalf("the urn is a %s", class)
	}
	request := &entities.PickupRequest{Pickup: pickup.GetPickup()}
	if !mustAlive(t, s, build, "PickupPresent", request) {
		t.Fatal("a placed pickup was gone")
	}
	if !mustAlive(t, s, build, "RemovePickup", request) || mustAlive(t, s, build, "PickupPresent", request) {
		t.Fatal("a removed pickup was still there")
	}
}

// TestEntityCallsServeEveryKind moves, hides, shows and removes one entity of
// each kind through the entity calls alone.
func TestEntityCallsServeEveryKind(t *testing.T) {
	// Place one of each.
	s := newSandbox(Config{})
	build := &Build{Manifest: &wasm.Manifest{Slug: "test", Version: "1"}}
	unit := &npcs.NpcResponse{}
	mustAnswer(t, s, build, "SpawnNpc", &npcs.NpcOptions{ClassName: "npc_trooper"}, unit)
	pickup := &entities.PickupResponse{}
	mustAnswer(t, s, build, "CreatePickup", &entities.CreatePickupRequest{}, pickup)
	placed := map[string]uint32{
		"model":    mustObject(t, s, build, "CreateModel", &objectspb.ModelOptions{Resource: "models/house.vmdl"}),
		"text":     mustObject(t, s, build, "CreateText", &objectspb.TextOptions{Text: "rent"}),
		"particle": mustObject(t, s, build, "CreateParticle", &objectspb.ParticleOptions{Resource: "particles/glow.vpcf"}),
		"unit":     unit.GetNpc(),
		"pickup":   pickup.GetPickup(),
		"entity":   mustCreate(t, s, build, &entities.EntityOptions{DesignerName: "prop_dynamic"}),
	}

	for kind, handle := range placed {
		// Move it, then turn it in place.
		mustCallOK(t, s, build, "MoveEntity", &entities.MoveEntityRequest{Entity: handle, Position: &geometry.Vec3{X: 8}})
		mustCallOK(t, s, build, "MoveEntity", &entities.MoveEntityRequest{Entity: handle, Facing: &geometry.EulerAngles{Yaw: 30}})
		if place := mustPosition(t, s, build, handle); place.GetPosition().GetX() != 8 || place.GetFacing().GetYaw() != 30 {
			t.Fatalf("%s moved to %+v", kind, place)
		}

		// Hide and show it, for a player the server can hold.
		mustCallOK(t, s, build, "SetEntityHidden", &entities.SetEntityHiddenRequest{Entity: handle, Hidden: true})
		mustCallOK(t, s, build, "ShowEntityOnlyTo", &entities.ShowEntityOnlyToRequest{Entity: handle, Players: []int32{0}})
		mustCallOK(t, s, build, "ShowEntityToAll", &entities.EntityRequest{Entity: handle})
		if reply := callMethod(s, build, "ShowEntityOnlyTo", &entities.ShowEntityOnlyToRequest{Entity: handle, Players: []int32{64}}); reply.GetError() != "player slot out of range" {
			t.Fatalf("%s shown to slot 64 = %q", kind, reply.GetError())
		}

		// Remove it once.
		if !mustAlive(t, s, build, "RemoveEntity", &entities.EntityRequest{Entity: handle}) {
			t.Fatalf("%s was gone before its removal", kind)
		}
		if reply := callMethod(s, build, "SetEntityHidden", &entities.SetEntityHiddenRequest{Entity: handle}); reply.GetError() != "the mod did not create the entity" {
			t.Fatalf("removed %s hidden = %q", kind, reply.GetError())
		}
		if reply := callMethod(s, build, "MoveEntity", &entities.MoveEntityRequest{Entity: handle}); reply.GetError() != "no live entity has that handle" {
			t.Fatalf("removed %s moved = %q", kind, reply.GetError())
		}
	}
}

// TestModWorlds checks that each mod owns what it placed, as the host's
// per-mod world does: another mod cannot remove it, a reload takes the old
// instance's world out of the index, and a failed reload puts it back.
func TestModWorlds(t *testing.T) {
	s := newSandbox(Config{})
	board := &Build{Manifest: &wasm.Manifest{Slug: "board", Version: "1"}}
	hud := &Build{Manifest: &wasm.Manifest{Slug: "hud", Version: "1"}}
	named := func(name string) []*entities.KeyValue {
		return []*entities.KeyValue{{Key: "targetname", Value: &entities.EntityValue{Value: &entities.EntityValue_Text{Text: name}}}}
	}

	// Each mod creates an entity and a model.
	tile := mustCreate(t, s, board, &entities.EntityOptions{DesignerName: "prop_dynamic", KeyValues: named("tile")})
	mustCreate(t, s, hud, &entities.EntityOptions{DesignerName: "prop_dynamic", KeyValues: named("marker")})
	house := mustObject(t, s, board, "CreateModel", &objectspb.ModelOptions{Resource: "models/house.vmdl"})
	mustObject(t, s, hud, "CreateModel", &objectspb.ModelOptions{Resource: "models/lamp.vmdl"})
	houseEntity := mustObjectEntity(t, s, board, house)

	// Every mod finds every entity, but only its creator removes one.
	if found := mustFindByName(t, s, hud, "tile"); len(found) != 1 || found[0] != tile {
		t.Fatalf("hud FindEntitiesByName(tile) = %v, want [%d]", found, tile)
	}
	request := &entities.EntityRequest{Entity: tile}
	if reply := callMethod(s, hud, "RemoveEntity", request); reply.GetError() != "the mod did not create the entity" {
		t.Fatalf("hud RemoveEntity(board's tile) = %q, want a refusal", reply.GetError())
	}

	// A reload takes board's entities and object entities out; hud's stay.
	taken := s.takeWorld("board")
	if found := mustFindByName(t, s, hud, "tile"); len(found) != 0 {
		t.Fatalf("after take, FindEntitiesByName(tile) = %v, want none", found)
	}
	if found := mustFind(t, s, hud, "prop_dynamic_override"); len(found) != 1 {
		t.Fatalf("after take, FindEntities(prop_dynamic_override) = %v, want hud's lamp only", found)
	}
	if reply := callMethod(s, board, "ObjectEntity", &objectspb.ObjectRequest{Object: house}); reply.GetError() != "no object has that identifier" {
		t.Fatalf("after take, ObjectEntity(house) = %q, want no such object", reply.GetError())
	}
	if found := mustFindByName(t, s, hud, "marker"); len(found) != 1 {
		t.Fatalf("after take, FindEntitiesByName(marker) = %v, want hud's marker", found)
	}

	// The new instance places its own model. When it fails, its own world goes
	// and the old one comes back whole.
	if fresh := mustObject(t, s, board, "CreateModel", &objectspb.ModelOptions{Resource: "models/house.vmdl"}); fresh == house {
		t.Fatalf("reloaded CreateModel = %d, the old instance's handle", fresh)
	}
	s.takeWorld("board")
	s.restoreWorld("board", taken)
	if found := mustFindByName(t, s, hud, "tile"); len(found) != 1 || found[0] != tile {
		t.Fatalf("after restore, FindEntitiesByName(tile) = %v, want [%d]", found, tile)
	}
	if got := mustObjectEntity(t, s, board, house); got != houseEntity {
		t.Fatalf("after restore, ObjectEntity(house) = %d, want %d", got, houseEntity)
	}
	if found := mustFind(t, s, hud, "prop_dynamic_override"); len(found) != 2 {
		t.Fatalf("after restore, FindEntities(prop_dynamic_override) = %v, want house and lamp", found)
	}
	if !mustAlive(t, s, board, "RemoveEntity", request) {
		t.Fatal("after restore, board's RemoveEntity(tile) found it gone")
	}

	// A placement past float32's range is refused, as the host places in
	// float32.
	far := &entities.EntityOptions{DesignerName: "prop_dynamic", Position: &geometry.Vec3{X: 1e39}}
	if reply := callMethod(s, board, "CreateEntity", far); reply.GetError() != "entity placement is nonfinite" {
		t.Fatalf("CreateEntity at 1e39 = %q, want nonfinite", reply.GetError())
	}
}

// mustAnswer makes one call and decodes its response.
func mustAnswer(t *testing.T, s *Sandbox, build *Build, method string, request interface{ MarshalVT() ([]byte, error) }, response interface{ UnmarshalVT([]byte) error }) {
	t.Helper()
	reply := callMethod(s, build, method, request)
	if reply.GetError() != "" {
		t.Fatalf("%s: %s", method, reply.GetError())
	}
	if err := response.UnmarshalVT(reply.GetResponse()); err != nil {
		t.Fatal(err)
	}
}

func mustCreate(t *testing.T, s *Sandbox, build *Build, options *entities.EntityOptions) uint32 {
	t.Helper()
	reply := callMethod(s, build, "CreateEntity", options)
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

func mustWrite(t *testing.T, s *Sandbox, build *Build, request *fields.WriteFieldRequest) {
	t.Helper()
	mustCallOK(t, s, build, "WriteField", request)
}

func mustWriteList(t *testing.T, s *Sandbox, build *Build, request *fields.WriteFieldListRequest) {
	t.Helper()
	mustCallOK(t, s, build, "WriteFieldList", request)
}

func mustText(t *testing.T, s *Sandbox, build *Build, handle uint32, field string) string {
	t.Helper()
	request, _ := (&fields.ReadFieldRequest{
		Entity:    handle,
		ClassName: "CBaseEntity",
		Field:     field,
		Type:      fields.FieldType_FIELD_TYPE_STRING,
	}).MarshalVT()
	reply := s.answer(build, &serviceCalls{}, &wasm.Call{Method: "ReadField", Request: request})
	if reply.GetError() != "" {
		t.Fatal(reply.GetError())
	}
	response := &fields.FieldResponse{}
	if err := response.UnmarshalVT(reply.GetResponse()); err != nil {
		t.Fatal(err)
	}
	return response.GetValue().GetText()
}

func mustList(t *testing.T, s *Sandbox, build *Build, handle uint32, field string, kind fields.FieldType) []*fields.FieldValue {
	t.Helper()
	reply := callMethod(s, build, "ReadFieldList", &fields.ReadFieldRequest{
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

func mustAlive(t *testing.T, s *Sandbox, build *Build, method string, request interface{ MarshalVT() ([]byte, error) }) bool {
	t.Helper()
	reply := callMethod(s, build, method, request)
	if reply.GetError() != "" {
		t.Fatal(reply.GetError())
	}
	response := &entities.AliveResponse{}
	if err := response.UnmarshalVT(reply.GetResponse()); err != nil {
		t.Fatal(err)
	}
	return response.GetAlive()
}

func mustObject(t *testing.T, s *Sandbox, build *Build, method string, request interface{ MarshalVT() ([]byte, error) }) uint32 {
	t.Helper()
	reply := callMethod(s, build, method, request)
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

func mustObjectEntity(t *testing.T, s *Sandbox, build *Build, object uint32) uint32 {
	t.Helper()
	reply := callMethod(s, build, "ObjectEntity", &objectspb.ObjectRequest{Object: object})
	if reply.GetError() != "" {
		t.Fatal(reply.GetError())
	}
	response := &entities.EntityResponse{}
	if err := response.UnmarshalVT(reply.GetResponse()); err != nil {
		t.Fatal(err)
	}
	return response.GetEntity()
}

func mustCallOK(t *testing.T, s *Sandbox, build *Build, method string, request interface{ MarshalVT() ([]byte, error) }) {
	t.Helper()
	if reply := callMethod(s, build, method, request); reply.GetError() != "" {
		t.Fatal(reply.GetError())
	}
}

func callMethod(s *Sandbox, build *Build, method string, request interface{ MarshalVT() ([]byte, error) }) *wasm.Reply {
	payload, _ := request.MarshalVT()
	return s.answer(build, &serviceCalls{}, &wasm.Call{Method: method, Request: payload})
}

func float32Ptr(v float32) *float32 { return &v }
