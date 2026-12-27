package world

import (
	"math"
	"slices"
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

// TestFindMapEntities finds the map's entities by name and class. Their
// handles count up from FirstEntity, and two panels that share a class each
// keep their own place.
func TestFindMapEntities(t *testing.T) {
	// Find the first panel by its name, which matches exactly, as in the game.
	w := New(testMap(), discard)
	found := mustFindByName(t, w, board, "go")
	if len(found) != 1 || found[0] != FirstEntity {
		t.Fatalf("FindEntitiesByName(go) = %v, want [%d]", found, FirstEntity)
	}
	if missing := mustFindByName(t, w, board, "missing"); len(missing) != 0 {
		t.Fatalf("FindEntitiesByName(missing) = %v, want none", missing)
	}
	place := mustPosition(t, w, board, found[0]).GetPosition()
	if place.GetX() != 625 || place.GetY() != -700 || place.GetZ() != 0.1 {
		t.Fatalf("go position = %+v, want 625,-700,0.1", place)
	}
	if name := mustName(t, w, board, found[0]); name != "go" {
		t.Fatalf("EntityName = %q, want go", name)
	}
	if class := mustClass(t, w, board, found[0]); class != "point_clientui_world_panel" {
		t.Fatalf("EntityClass designer = %q, want point_clientui_world_panel", class)
	}

	// Find the other panel.
	if panels := mustFind(t, w, board, "point_clientui_world_panel"); len(panels) != 2 {
		t.Fatalf("FindEntities(point_clientui_world_panel) = %v, want 2", panels)
	}
	brown := mustFindByName(t, w, board, "brown1")
	if len(brown) != 1 {
		t.Fatalf("FindEntitiesByName(brown1) = %v, want 1", brown)
	}
	if place := mustPosition(t, w, board, brown[0]).GetPosition(); place.GetX() != 500 || place.GetY() != -700 {
		t.Fatalf("brown1 position = %+v, want 500,-700", place)
	}
}

// TestEntityPositions places many entities in one call, in the order asked, and
// leaves out one that is gone.
func TestEntityPositions(t *testing.T) {
	w := New(testMap(), discard)
	panel := mustFindByName(t, w, board, "go")[0]
	start := mustFind(t, w, board, "info_target")[0]
	response := &entities.EntityPositionsResponse{}
	mustAnswer(t, w, board, "EntityPositions", &entities.EntityPositionsRequest{
		Entities: []uint32{start, FirstEntity + 99, panel},
	}, response)
	placements := response.GetPlacements()
	if got, want := placements.GetEntities(), []uint32{start, panel}; !slices.Equal(got, want) {
		t.Fatalf("EntityPositions entities = %v, want %v", got, want)
	}
	values := placements.GetValues()
	if len(values) != 18 {
		t.Fatalf("EntityPositions holds %d values, want 18", len(values))
	}
	if want := []float32{10, 20, 30, 0, 90, 0, 0, 0, 0}; !slices.Equal(values[:9], want) {
		t.Fatalf("start = %v, want %v", values[:9], want)
	}
	if want := []float32{625, -700, 0.1}; !slices.Equal(values[9:12], want) {
		t.Fatalf("go position = %v, want %v", values[9:12], want)
	}
}

// TestMoveEntities moves many entities in one call. One that is gone does not
// stop the others, and a list of the wrong length moves nothing.
func TestMoveEntities(t *testing.T) {
	w := New(testMap(), discard)
	panel := mustFindByName(t, w, board, "go")[0]
	start := mustFind(t, w, board, "info_target")[0]
	const gone = FirstEntity + 99
	response := &entities.MoveEntitiesResponse{}
	mustAnswer(t, w, board, "MoveEntities", &entities.MoveEntitiesRequest{
		Entities:  []uint32{start, gone, panel},
		Positions: []float32{1, 2, 3, 0, 0, 0, 4, 5, 6},
	}, response)
	if got := response.GetResult(); !slices.Equal(got.GetUnmoved(), []uint32{gone}) || got.GetError() != errNotLive.Error() {
		t.Fatalf("unmoved = %v with reason %q, want %d and %q", got.GetUnmoved(), got.GetError(), gone, errNotLive)
	}

	// A short list is refused.
	short := callMethod(w, board, "MoveEntities", &entities.MoveEntitiesRequest{
		Entities: []uint32{start, panel}, Facings: []float32{0, 45, 0},
	})
	if short.GetError() != "each list needs three numbers for each entity" {
		t.Fatalf("a short list answered %q", short.GetError())
	}

	// The two live ones moved once and kept the way they face.
	places := &entities.EntityPositionsResponse{}
	mustAnswer(t, w, board, "EntityPositions", &entities.EntityPositionsRequest{Entities: []uint32{start, panel}}, places)
	want := []float32{1, 2, 3, 0, 90, 0, 0, 0, 0, 4, 5, 6, 0, 0, 0, 0, 0, 0}
	if got := places.GetPlacements().GetValues(); !slices.Equal(got, want) {
		t.Fatalf("places = %v, want %v", got, want)
	}
}

// discard drops the lines a world logs.
func discard(string, string) {}

// TestMoveEntitiesNonfinite refuses to move an entity of a batch by NaN or
// infinity, and moves the others.
func TestMoveEntitiesNonfinite(t *testing.T) {
	const refused = "a move needs finite numbers"
	w := New(testMap(), discard)
	panel := mustFindByName(t, w, board, "go")[0]
	start := mustFind(t, w, board, "info_target")[0]
	nan, inf := float32(math.NaN()), float32(math.Inf(1))
	for name, request := range map[string]*entities.MoveEntitiesRequest{
		"position": {Positions: []float32{1, nan, 3, 4, 5, 6}},
		"facing":   {Positions: []float32{1, 2, 3, 4, 5, 6}, Facings: []float32{0, inf, 0, 0, 0, 0}},
		"velocity": {Positions: []float32{1, 2, 3, 4, 5, 6}, Velocities: []float32{0, 0, nan, 0, 0, 0}},
	} {
		request.Entities = []uint32{start, panel}
		before := entityPlace(t, w, start)
		response := &entities.MoveEntitiesResponse{}
		mustAnswer(t, w, board, "MoveEntities", request, response)
		if got := response.GetResult(); !slices.Equal(got.GetUnmoved(), []uint32{start}) || got.GetError() != refused {
			t.Errorf("%s: unmoved = %v with reason %q, want %d and %q", name, got.GetUnmoved(), got.GetError(), start, refused)
		}
		if got := entityPlace(t, w, start); !slices.Equal(got, before) {
			t.Errorf("%s: the refused entity went from %v to %v", name, before, got)
		}
		if got := entityPlace(t, w, panel)[:3]; !slices.Equal(got, []float32{4, 5, 6}) {
			t.Errorf("%s: the other entity stands at %v", name, got)
		}
	}
}

// TestMoveLeavesOutNonfinite moves one entity by the parts that are finite, says
// once which part it left out, and still answers only whether the entity is
// there.
func TestMoveLeavesOutNonfinite(t *testing.T) {
	var logged []string
	w := New(testMap(), func(mod, text string) { logged = append(logged, mod+": "+text) })
	nan, inf := math.NaN(), math.Inf(1)

	// Make a unit and a model.
	unit := &npcs.NpcResponse{}
	mustAnswer(t, w, board, "SpawnNpc", &npcs.NpcOptions{ClassName: "npc_trooper", Position: &geometry.Vec3{}}, unit)
	npc := unit.GetNpc()
	object := &objectspb.ObjectResponse{}
	mustAnswer(t, w, board, "CreateModel", &objectspb.ModelOptions{Resource: "models/a.vmdl"}, object)
	model := object.GetObject()

	// A bad velocity leaves the good position and facing, on every call.
	for range 2 {
		mustCallOK(t, w, board, "MoveEntity", &entities.MoveEntityRequest{
			Entity: model, Position: &geometry.Vec3{X: 1}, Facing: &geometry.EulerAngles{Yaw: 30}, Velocity: &geometry.Vec3{Z: nan},
		})
	}
	if got, want := entityPlace(t, w, model)[:6], []float32{1, 0, 0, 0, 30, 0}; !slices.Equal(got, want) {
		t.Errorf("the model stands at %v, want %v", got, want)
	}
	there := &entities.AliveResponse{}
	mustAnswer(t, w, board, "MoveNpc", &npcs.MoveNpcRequest{
		Npc: npc, Position: &geometry.Vec3{X: 2}, Velocity: &geometry.Vec3{X: inf},
	}, there)
	if got := entityPlace(t, w, npc)[:3]; !there.GetAlive() || !slices.Equal(got, []float32{2, 0, 0}) {
		t.Errorf("the unit is alive %v at %v", there.GetAlive(), got)
	}

	// A bad position leaves the entity where it is and turns it.
	mustCallOK(t, w, board, "MoveObject", &objectspb.MoveObjectRequest{
		Object: model, Position: &geometry.Vec3{Y: nan}, Facing: &geometry.EulerAngles{Yaw: 60},
	})
	if got, want := entityPlace(t, w, model)[:6], []float32{1, 0, 0, 0, 60, 0}; !slices.Equal(got, want) {
		t.Errorf("the model stands at %v, want %v", got, want)
	}

	// An entity that is gone is gone, whatever its numbers.
	gone := &entities.MoveEntityRequest{Entity: FirstEntity + 99, Facing: &geometry.EulerAngles{Yaw: nan}}
	if got := callMethod(w, board, "MoveEntity", gone).GetError(); got != errNotLive.Error() {
		t.Errorf("a gone entity answered %q", got)
	}
	want := []string{
		board.GetSlug() + ": MoveEntity: left out a velocity that is not finite",
		board.GetSlug() + ": MoveNpc: left out a velocity that is not finite",
		board.GetSlug() + ": MoveObject: left out a position that is not finite",
	}
	if !slices.Equal(logged, want) {
		t.Errorf("logged %q, want %q", logged, want)
	}
}

// entityPlace returns the nine numbers EntityPositions gives for one entity.
func entityPlace(t *testing.T, w *World, handle uint32) []float32 {
	t.Helper()
	places := &entities.EntityPositionsResponse{}
	mustAnswer(t, w, board, "EntityPositions", &entities.EntityPositionsRequest{Entities: []uint32{handle}}, places)
	return places.GetPlacements().GetValues()
}

// TestBatchLimits refuses a call that takes too many entities.
func TestBatchLimits(t *testing.T) {
	w := New(testMap(), discard)
	many := make([]uint32, maxEntities+1)
	for method, call := range map[string]struct {
		request hostcall.Message
		want    string
	}{
		"EntityPositions": {&entities.EntityPositionsRequest{Entities: many}, "a call places at most 5000 entities, and this one asks for 5001"},
		"MoveEntities":    {&entities.MoveEntitiesRequest{Entities: many}, "a call moves at most 5000 entities, and this one asks for 5001"},
	} {
		if got := callMethod(w, board, method, call.request).GetError(); got != call.want {
			t.Errorf("%s answered %q, want %q", method, got, call.want)
		}
	}
}

// TestReadFields reads two fields of many entities in one call. An entity that
// is gone and a field one entity lacks leave the other values in place.
func TestReadFields(t *testing.T) {
	w := New(testMap(), discard)
	panel := mustFindByName(t, w, board, "go")[0]
	start := mustFind(t, w, board, "info_target")[0]
	const gone = FirstEntity + 99
	response := &fields.ReadFieldsResponse{}
	mustAnswer(t, w, board, "ReadFields", &fields.ReadFieldsRequest{
		Entities: []uint32{start, gone, panel},
		Fields: []*fields.FieldName{
			{Field: "origin", Type: fields.FieldType_FIELD_TYPE_VECTOR},
			{Field: "m_flHeight", Type: fields.FieldType_FIELD_TYPE_FLOAT32},
		},
	}, response)

	// Both columns are in step with the live entities.
	read := response.GetRead()
	if got, want := read.GetEntities(), []uint32{start, panel}; !slices.Equal(got, want) {
		t.Fatalf("entities = %v, want %v", got, want)
	}
	if got, want := read.GetGone(), []uint32{gone}; !slices.Equal(got, want) {
		t.Fatalf("gone = %v, want %v", got, want)
	}
	origins, heights := read.GetColumns()[0], read.GetColumns()[1]
	if got, want := origins.GetNumbers(), []float64{10, 20, 30, 625, -700, 0.1}; !slices.Equal(got, want) {
		t.Fatalf("origins = %v, want %v", got, want)
	}
	if got, want := heights.GetNumbers(), []float64{0, 200}; !slices.Equal(got, want) {
		t.Fatalf("heights = %v, want %v", got, want)
	}

	// Only the entity without a height is refused, with the reason.
	if len(origins.GetRefused()) != 0 || origins.GetError() != "" {
		t.Fatalf("origins refused %v: %s", origins.GetRefused(), origins.GetError())
	}
	if got, want := heights.GetRefused(), []uint32{start}; !slices.Equal(got, want) || heights.GetError() == "" {
		t.Fatalf("heights refused %v with reason %q, want %v and a reason", got, heights.GetError(), want)
	}

	// A call that asks for too much is refused whole.
	reply := callMethod(w, board, "ReadFields", &fields.ReadFieldsRequest{
		Entities: make([]uint32, 5001),
		Fields:   []*fields.FieldName{{Field: "origin", Type: fields.FieldType_FIELD_TYPE_VECTOR}, {Field: "m_flHeight", Type: fields.FieldType_FIELD_TYPE_FLOAT32}},
	})
	if want := "a call reads at most 10000 values, and this one asks for 10002"; reply.GetError() != want {
		t.Fatalf("a call for 10002 values answered %q, want %q", reply.GetError(), want)
	}
}

// TestReadMapField reads a map entity's width and height through the generic
// schema table, which takes the keyvalue's name too.
func TestReadMapField(t *testing.T) {
	w := New(testMap(), discard)
	for field, want := range map[string]float64{"m_flWidth": 200, "m_flHeight": 200, "width": 200} {
		if got := mustFloat(t, w, board, FirstEntity, field); got != want {
			t.Fatalf("%s = %v, want %v", field, got, want)
		}
	}
}

// TestRefusedReads answers a stale handle, an unknown type and a request that
// does not decode as the host does, and leaves another part's method alone.
func TestRefusedReads(t *testing.T) {
	w := New(testMap(), discard)
	if reply := callMethod(w, board, "EntityName", &entities.EntityRequest{Entity: FirstEntity + 99}); reply.GetError() != "no live entity has that handle" {
		t.Fatalf("stale EntityName answered %q", reply.GetError())
	}
	if reply := callMethod(w, board, "ReadField", &fields.ReadFieldRequest{Entity: FirstEntity, Field: "width"}); reply.GetError() != "the field type is unknown" {
		t.Fatalf("untyped ReadField answered %q", reply.GetError())
	}
	if reply := w.Answer(board, &wasm.Call{Method: "EntityName", Request: []byte{0xff}}); reply.GetError() != "the EntityName request is malformed" {
		t.Fatalf("malformed EntityName answered %q", reply.GetError())
	}
	if reply := w.Answer(board, &wasm.Call{Method: "Teleport"}); reply != nil {
		t.Fatalf("Teleport answered %v, want no answer", reply)
	}
}

// TestPrefabEntity finds an entity a lump stores as [PR#]start, a prefab's
// name, only as start, as the game does. Its placement is text and its width
// a number.
func TestPrefabEntity(t *testing.T) {
	// Find it by the name without the prefix.
	w := New(testMap(), discard)
	found := mustFindByName(t, w, board, "start")
	if len(found) != 1 {
		t.Fatalf("FindEntitiesByName(start) = %v, want 1", found)
	}
	if stored := mustFindByName(t, w, board, "[PR#]start"); len(stored) != 0 {
		t.Fatalf("FindEntitiesByName([PR#]start) = %v, want none", stored)
	}
	if name := mustName(t, w, board, found[0]); name != "start" {
		t.Fatalf("EntityName = %q, want start", name)
	}

	// Read what the lump gave it.
	if width := mustFloat(t, w, board, found[0], "m_flWidth"); width != 64 {
		t.Fatalf("m_flWidth = %v, want 64", width)
	}
	if place := mustPosition(t, w, board, found[0]); place.GetPosition().GetZ() != 30 || place.GetFacing().GetYaw() != 90 {
		t.Fatalf("start placement = %+v, want z 30 and yaw 90", place)
	}
}

// TestModWorlds checks that each mod owns what it placed, as the host's
// per-mod world does: another mod cannot remove it, a reload takes the old
// instance's world out of the index, and a failed reload puts it back.
func TestModWorlds(t *testing.T) {
	// Each mod creates an entity and a model.
	w := New(nil, discard)
	hud := &wasm.Manifest{Slug: "hud", Version: "1"}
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
	taken := w.Take(board.GetSlug())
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
	w.Take(board.GetSlug())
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
}

// callMethod makes one of a mod's calls and returns the reply.
func callMethod(w *World, manifest *wasm.Manifest, method string, request hostcall.Message) *wasm.Reply {
	payload, _ := request.MarshalVT()
	return w.Answer(manifest, &wasm.Call{Method: method, Request: payload})
}

// mustCallOK makes a call that answers nothing.
func mustCallOK(t *testing.T, w *World, manifest *wasm.Manifest, method string, request hostcall.Message) {
	t.Helper()
	if reply := callMethod(w, manifest, method, request); reply.GetError() != "" {
		t.Fatalf("%s: %s", method, reply.GetError())
	}
}

// mustAnswer makes one call and decodes its response.
func mustAnswer(t *testing.T, w *World, manifest *wasm.Manifest, method string, request, response hostcall.Message) {
	t.Helper()
	reply := callMethod(w, manifest, method, request)
	if reply.GetError() != "" {
		t.Fatalf("%s: %s", method, reply.GetError())
	}
	if err := response.UnmarshalVT(reply.GetResponse()); err != nil {
		t.Fatal(err)
	}
}

// mustCreate creates an entity and returns its handle.
func mustCreate(t *testing.T, w *World, manifest *wasm.Manifest, options *entities.EntityOptions) uint32 {
	t.Helper()
	response := &entities.EntityResponse{}
	mustAnswer(t, w, manifest, "CreateEntity", options, response)
	if response.GetEntity() == 0 {
		t.Fatal("CreateEntity returned handle 0")
	}
	return response.GetEntity()
}

// mustObject places an object with method and returns its number.
func mustObject(t *testing.T, w *World, manifest *wasm.Manifest, method string, request hostcall.Message) uint32 {
	t.Helper()
	response := &objectspb.ObjectResponse{}
	mustAnswer(t, w, manifest, method, request, response)
	if response.GetObject() == 0 {
		t.Fatalf("%s returned object 0", method)
	}
	return response.GetObject()
}

// mustObjectEntity returns the entity of an object.
func mustObjectEntity(t *testing.T, w *World, manifest *wasm.Manifest, object uint32) uint32 {
	t.Helper()
	response := &entities.EntityResponse{}
	mustAnswer(t, w, manifest, "ObjectEntity", &objectspb.ObjectRequest{Object: object}, response)
	return response.GetEntity()
}

// mustAlive makes a call that answers whether what it names was there.
func mustAlive(t *testing.T, w *World, manifest *wasm.Manifest, method string, request hostcall.Message) bool {
	t.Helper()
	response := &entities.AliveResponse{}
	mustAnswer(t, w, manifest, method, request, response)
	return response.GetAlive()
}

// mustFindByName returns the entities with a targetname.
func mustFindByName(t *testing.T, w *World, manifest *wasm.Manifest, name string) []uint32 {
	t.Helper()
	response := &entities.EntitiesResponse{}
	mustAnswer(t, w, manifest, "FindEntitiesByName", &entities.FindEntitiesByNameRequest{Name: name}, response)
	return response.GetEntities()
}

// mustFind returns the entities of a designer class.
func mustFind(t *testing.T, w *World, manifest *wasm.Manifest, class string) []uint32 {
	t.Helper()
	response := &entities.EntitiesResponse{}
	mustAnswer(t, w, manifest, "FindEntities", &entities.FindEntitiesRequest{ClassName: class}, response)
	return response.GetEntities()
}

// mustPosition returns where an entity stands.
func mustPosition(t *testing.T, w *World, manifest *wasm.Manifest, handle uint32) *entities.EntityPlacement {
	t.Helper()
	response := &entities.EntityPositionResponse{}
	mustAnswer(t, w, manifest, "EntityPosition", &entities.EntityRequest{Entity: handle}, response)
	return response.GetPlacement()
}

// mustName returns an entity's targetname.
func mustName(t *testing.T, w *World, manifest *wasm.Manifest, handle uint32) string {
	t.Helper()
	response := &entities.EntityNameResponse{}
	mustAnswer(t, w, manifest, "EntityName", &entities.EntityRequest{Entity: handle}, response)
	return response.GetName()
}

// mustClass returns an entity's designer class.
func mustClass(t *testing.T, w *World, manifest *wasm.Manifest, handle uint32) string {
	t.Helper()
	response := &entities.EntityClassResponse{}
	mustAnswer(t, w, manifest, "EntityClass", &entities.EntityRequest{Entity: handle}, response)
	return response.GetName().GetDesignerName()
}

// mustFloat returns a field of an entity as a number.
func mustFloat(t *testing.T, w *World, manifest *wasm.Manifest, handle uint32, field string) float64 {
	t.Helper()
	response := &fields.FieldResponse{}
	mustAnswer(t, w, manifest, "ReadField", &fields.ReadFieldRequest{
		Entity:    handle,
		ClassName: "CPointClientUIWorldPanel",
		Field:     field,
		Type:      fields.FieldType_FIELD_TYPE_FLOAT32,
	}, response)
	number, ok := response.GetValue().GetValue().(*fields.FieldValue_Number)
	if !ok {
		t.Fatalf("ReadField(%s) = %v, want a number", field, response.GetValue())
	}
	return number.Number
}

// mustText returns a field of an entity as text.
func mustText(t *testing.T, w *World, manifest *wasm.Manifest, handle uint32, field string) string {
	t.Helper()
	response := &fields.FieldResponse{}
	mustAnswer(t, w, manifest, "ReadField", &fields.ReadFieldRequest{
		Entity:    handle,
		ClassName: "CBaseEntity",
		Field:     field,
		Type:      fields.FieldType_FIELD_TYPE_STRING,
	}, response)
	return response.GetValue().GetText()
}

// mustList returns the elements of an entity's list field.
func mustList(t *testing.T, w *World, manifest *wasm.Manifest, handle uint32, field string, kind fields.FieldType) []*fields.FieldValue {
	t.Helper()
	response := &fields.FieldListResponse{}
	mustAnswer(t, w, manifest, "ReadFieldList", &fields.ReadFieldRequest{
		Entity:    handle,
		ClassName: "CInfoOffscreenPanoramaTexture",
		Field:     field,
		Type:      kind,
	}, response)
	return response.GetValues()
}
