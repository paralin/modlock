package world

import (
	"testing"

	"github.com/paralin/modlock/src/geometry"
	"github.com/paralin/modlock/src/wasm"
	"github.com/paralin/modlock/src/wasm/entities"
	"github.com/paralin/modlock/src/wasm/npcs"
	objectspb "github.com/paralin/modlock/src/wasm/objects"
)

// TestModelObject places a model, whose number is its entity's handle, moves
// it by that number and removes it with its entity.
func TestModelObject(t *testing.T) {
	// Place a model from the mod's content addon.
	w := New(nil, discard)
	manifest := &wasm.Manifest{Slug: "test", Version: "1"}
	model := mustObject(t, w, manifest, "CreateModel", &objectspb.ModelOptions{
		Resource: "models/{addon}/house.vmdl",
		Position: &geometry.Vec3{X: 5, Y: 6, Z: 7},
		Facing:   &geometry.EulerAngles{Yaw: 45},
		Scale:    new(float32(2)),
	})
	entity := mustObjectEntity(t, w, manifest, model)
	if entity == 0 || entity != model {
		t.Fatalf("ObjectEntity = %d, want the object's number %d", entity, model)
	}
	if found := mustFind(t, w, manifest, "prop_dynamic_override"); len(found) != 1 || found[0] != entity {
		t.Fatalf("model entities = %v, want [%d]", found, entity)
	}
	if path := mustText(t, w, manifest, entity, "m_ModelName"); path != "models/test-1/house.vmdl" {
		t.Fatalf("model path = %q, want models/test-1/house.vmdl", path)
	}

	// Move it, leaving its facing out.
	mustCallOK(t, w, manifest, "MoveObject", &objectspb.MoveObjectRequest{
		Object:   model,
		Position: &geometry.Vec3{X: 8, Y: 9, Z: 10},
	})
	moved := mustPosition(t, w, manifest, entity)
	if moved.GetPosition().GetX() != 8 || moved.GetPosition().GetZ() != 10 {
		t.Fatalf("moved model = %+v, want 8,9,10", moved.GetPosition())
	}
	if moved.GetFacing().GetYaw() != 45 {
		t.Fatalf("MoveObject without facing changed yaw to %v", moved.GetFacing().GetYaw())
	}

	// Remove it.
	mustCallOK(t, w, manifest, "RemoveObject", &objectspb.ObjectRequest{Object: model})
	if found := mustFind(t, w, manifest, "prop_dynamic_override"); len(found) != 0 {
		t.Fatalf("RemoveObject left the model entity: %v", found)
	}
	if reply := callMethod(w, manifest, "ObjectEntity", &objectspb.ObjectRequest{Object: model}); reply.GetError() != "no object has that identifier" {
		t.Fatalf("removed object = %q", reply.GetError())
	}
}

// TestTextObject places a text, which alone has words to set and has no entity
// to name.
func TestTextObject(t *testing.T) {
	// Place it beside a model.
	w := New(nil, discard)
	model := mustObject(t, w, board, "CreateModel", &objectspb.ModelOptions{Resource: "models/house.vmdl"})
	text := mustObject(t, w, board, "CreateText", &objectspb.TextOptions{Text: "rent", Position: &geometry.Vec3{Z: 1}})
	if found := mustFind(t, w, board, "point_worldtext"); len(found) != 1 || found[0] != text {
		t.Fatalf("text entities = %v, want [%d]", found, text)
	}
	if reply := callMethod(w, board, "ObjectEntity", &objectspb.ObjectRequest{Object: text}); reply.GetError() != "the object is text, which has no entity" {
		t.Fatalf("ObjectEntity(text) = %q", reply.GetError())
	}

	// Set the words of each.
	mustCallOK(t, w, board, "SetText", &objectspb.SetTextRequest{Object: text, Text: "paid"})
	if reply := callMethod(w, board, "SetText", &objectspb.SetTextRequest{Object: model, Text: "no"}); reply.GetError() != "the object is not text" {
		t.Fatalf("SetText(model) = %q", reply.GetError())
	}
}

// TestEffectObjects places a particle and a fog volume. Killing the particle's
// entity leaves the object's number but not a live entity.
func TestEffectObjects(t *testing.T) {
	// Place both.
	w := New(nil, discard)
	particle := mustObject(t, w, board, "CreateParticle", &objectspb.ParticleOptions{
		Resource: "particles/test/go-square.vpcf",
		Position: &geometry.Vec3{X: 1},
	})
	fog := mustObject(t, w, board, "CreateFog", &objectspb.FogOptions{Position: &geometry.Vec3{Z: 2}, Strength: 0.4})
	if particle == 0 || fog == 0 {
		t.Fatalf("placed particle %d and fog %d, want a number for each", particle, fog)
	}
	for _, class := range []string{"info_particle_system", "env_volumetric_fog_volume"} {
		if found := mustFind(t, w, board, class); len(found) != 1 {
			t.Fatalf("FindEntities(%s) = %v, want 1", class, found)
		}
	}

	// Kill the particle.
	if !mustAlive(t, w, board, "FireInput", &entities.FireInputRequest{Entity: mustObjectEntity(t, w, board, particle), Input: "KILL"}) {
		t.Fatal("Kill on a particle entity reported it gone")
	}
	if reply := callMethod(w, board, "ObjectEntity", &objectspb.ObjectRequest{Object: particle}); reply.GetError() != "the object is no longer live" {
		t.Fatalf("killed particle = %q", reply.GetError())
	}
}

// TestRefusedObjects refuses a resource of another kind, and one whose path
// climbs.
func TestRefusedObjects(t *testing.T) {
	w := New(nil, discard)
	if reply := callMethod(w, board, "CreateModel", &objectspb.ModelOptions{Resource: "scripts/house.vmdl"}); reply.GetError() == "" {
		t.Fatal("CreateModel accepted a resource outside models/")
	}
	if reply := callMethod(w, board, "CreateParticle", &objectspb.ParticleOptions{Resource: "particles/../secret.vpcf"}); reply.GetError() == "" {
		t.Fatal("CreateParticle accepted a path with ..")
	}
}

// TestEntityCallsServeEveryKind moves, hides, shows and removes one entity of
// each kind through the entity calls alone.
func TestEntityCallsServeEveryKind(t *testing.T) {
	// Place one of each.
	w := New(nil, discard)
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

	// Treat each the same.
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

// TestObjectVisibility hides an object from players and shows it again, but
// refuses an entity that is not an object and a slot the server cannot hold.
func TestObjectVisibility(t *testing.T) {
	// Hide and show a model.
	w := New(nil, discard)
	manifest := &wasm.Manifest{Slug: "test", Version: "1"}
	model := mustObject(t, w, manifest, "CreateModel", &objectspb.ModelOptions{Resource: "models/house.vmdl"})
	mustCallOK(t, w, manifest, "SetObjectHidden", &objectspb.SetObjectHiddenRequest{Object: model, Hidden: true})
	mustCallOK(t, w, manifest, "ShowObjectOnlyTo", &objectspb.ShowObjectOnlyToRequest{Object: model, Players: []int32{0}})
	mustCallOK(t, w, manifest, "ShowObjectToAll", &objectspb.ObjectRequest{Object: model})

	// Refuse a slot past the server's, and an entity from CreateEntity.
	if reply := callMethod(w, manifest, "ShowObjectOnlyTo", &objectspb.ShowObjectOnlyToRequest{Object: model, Players: []int32{64}}); reply.GetError() != "player slot out of range" {
		t.Fatalf("shown to slot 64 = %q", reply.GetError())
	}
	prop := mustCreate(t, w, manifest, &entities.EntityOptions{DesignerName: "prop_dynamic"})
	if reply := callMethod(w, manifest, "SetObjectHidden", &objectspb.SetObjectHiddenRequest{Object: prop, Hidden: true}); reply.GetError() != "no object has that identifier" {
		t.Fatalf("an entity hidden as an object = %q", reply.GetError())
	}
}

// TestUnitsAndPickups moves a unit and looks for a pickup, and both calls say
// when the mod has removed what they name.
func TestUnitsAndPickups(t *testing.T) {
	// Move a unit, then remove it.
	w := New(nil, discard)
	manifest := &wasm.Manifest{Slug: "test", Version: "1"}
	unit := &npcs.NpcResponse{}
	mustAnswer(t, w, manifest, "SpawnNpc", &npcs.NpcOptions{ClassName: "npc_trooper"}, unit)
	move := &npcs.MoveNpcRequest{Npc: unit.GetNpc(), Position: &geometry.Vec3{X: 4}}
	if !mustAlive(t, w, manifest, "MoveNpc", move) {
		t.Fatal("a spawned unit was gone")
	}
	if place := mustPosition(t, w, manifest, unit.GetNpc()); place.GetPosition().GetX() != 4 {
		t.Fatalf("the unit moved to %+v, want x 4", place.GetPosition())
	}
	if !mustAlive(t, w, manifest, "RemoveNpc", &npcs.NpcRequest{Npc: unit.GetNpc()}) || mustAlive(t, w, manifest, "MoveNpc", move) {
		t.Fatal("a removed unit was still there")
	}

	// Look for a pickup of the urn's own class, before and after its removal.
	pickup := &entities.PickupResponse{}
	mustAnswer(t, w, manifest, "CreatePickup", &entities.CreatePickupRequest{Kind: entities.PickupKind_PICKUP_KIND_URN}, pickup)
	if class := mustClass(t, w, manifest, pickup.GetPickup()); class != "citadel_item_pickup_idol" {
		t.Fatalf("the urn is a %s", class)
	}
	request := &entities.PickupRequest{Pickup: pickup.GetPickup()}
	if !mustAlive(t, w, manifest, "PickupPresent", request) {
		t.Fatal("a placed pickup was gone")
	}
	if !mustAlive(t, w, manifest, "RemovePickup", request) || mustAlive(t, w, manifest, "PickupPresent", request) {
		t.Fatal("a removed pickup was still there")
	}
}
