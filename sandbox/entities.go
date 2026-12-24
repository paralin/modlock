package sandbox

// The sandbox keeps the session's entities so FindEntities,
// FindEntitiesByName, EntityPosition, EntityName, EntityClass and ReadField
// answer without the game. It loads the map first: for each built mod and
// then the project beside its services, the map archive maps/<map>.vpk, whose
// entity lumps the world resource lists (or default_ents when it lists none),
// and then the fixture data/sandbox-entities.json, an EntityFixture. It keeps
// the first source that reads whole and holds an entity. Names drop the
// prefab prefix [PR#] that lumps keep, because the game drops it.
//
// CreateEntity, SpawnNpc, CreatePickup, MoveEntity, RemoveEntity, WriteField
// and WriteFieldList then change that index the way the host's world does for a
// mod. A created entity is findable
// by its designer name and targetname, a field write is what ReadField reads
// back, and a list such as m_TargetEntities round-trips through ReadFieldList.

import (
	"math"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/pkg/errors"

	"github.com/paralin/modlock/source2/entitylump"
	"github.com/paralin/modlock/source2/vpk"
	"github.com/paralin/modlock/src/geometry"
	"github.com/paralin/modlock/src/wasm"
	"github.com/paralin/modlock/src/wasm/entities"
	"github.com/paralin/modlock/src/wasm/fields"
	"github.com/paralin/modlock/src/wasm/npcs"
)

// firstMapEntity is the first map entity handle, past every stand-in pawn
// handle, which start at firstEntity.
const firstMapEntity = 0x01000000

// entityFixtureFile is the name of the fixture in a data directory.
const entityFixtureFile = "sandbox-entities.json"

// schemaKeyValues maps a schema field name, as ReadField receives it, to the
// map keyvalue that stores that value. The names are generic Source 2 ones;
// a keyvalue's own name also matches.
var schemaKeyValues = map[string]string{
	"m_flWidth":             "width",
	"m_flHeight":            "height",
	"m_nRenderMode":         "rendermode",
	"m_iHealth":             "health",
	"m_iMaxHealth":          "max_health",
	"m_iTeamNum":            "teamnumber",
	"m_iName":               "targetname",
	"m_target":              "target",
	"m_iszModelName":        "model",
	"m_ModelName":           "model",
	"m_nSkin":               "skin",
	"m_nBody":               "body",
	"m_flGravityScale":      "gravity",
	"m_flDPI":               "panel_dpi",
	"m_flPanelDPI":          "panel_dpi",
	"m_bIgnoreInput":        "ignore_input",
	"m_flInteractDistance":  "interact_distance",
	"m_bLit":                "lit",
	"m_DialogXMLName":       "dialog_layout_name",
	"m_iszLayoutFile":       "dialog_layout_name",
	"m_iszDialogLayoutName": "dialog_layout_name",
	"m_bUseLocalOffset":     "useLocalOffset",
	"m_spawnflags":          "spawnflags",
}

// mapEntity is one map entity or one a mod created.
type mapEntity struct {
	// name is the entity's targetname, as the game matches it.
	name string
	// class is its designer class.
	class string
	// position and facing place it in the world.
	position *geometry.Vec3
	facing   *geometry.EulerAngles
	// keys are its keyvalues: decoded KeyValues3 from a lump, text from a
	// fixture, or the values CreateEntity and WriteField stored.
	keys map[string]any
	// lists holds the list fields WriteFieldList replaced, such as
	// m_TargetEntities, keyed by the field's leaf name.
	lists map[string]*fieldList
}

// fieldList is one list field, stored as ReadFieldList returns it.
type fieldList struct {
	kind   fields.FieldType
	values []*fields.FieldValue
}

// entityIndex holds one session's entities under stable handles, addressed
// by handle, targetname or designer class. A removed entity leaves a hole;
// later creates do not reuse its handle.
type entityIndex struct {
	// order holds the entities by handle, from firstMapEntity. A nil slot is
	// a handle that was removed.
	order []*mapEntity
	// byName and byClass list the live handles of each targetname and
	// designer class.
	byName  map[string][]uint32
	byClass map[string][]uint32
}

// newEntityIndex returns an index holding no entities.
func newEntityIndex() *entityIndex {
	return &entityIndex{byName: map[string][]uint32{}, byClass: map[string][]uint32{}}
}

// add records entity under the next handle and returns that handle.
func (idx *entityIndex) add(entity *mapEntity) uint32 {
	// Present the name as the game does, without its prefab prefix.
	if name := presentName(entity.name); name != entity.name {
		entity.name = name
		if entity.keys == nil {
			entity.keys = map[string]any{}
		}
		entity.keys["targetname"] = name
	}

	handle := firstMapEntity + uint32(len(idx.order))
	idx.order = append(idx.order, entity)
	if entity.class != "" {
		idx.byClass[entity.class] = append(idx.byClass[entity.class], handle)
	}
	if entity.name != "" {
		idx.byName[entity.name] = append(idx.byName[entity.name], handle)
	}
	return handle
}

// presentName is the targetname the game matches: a prefab's [PR#] prefix is
// dropped, and any other name is kept.
func presentName(name string) string {
	name, _ = strings.CutPrefix(name, prefabPrefix)
	return name
}

// prefabPrefix is the marker Hammer puts before the targetname of an entity
// placed from a prefab, such as [PR#]sapphire_trooper_detector. Compiled lumps
// keep it, but the game drops it at spawn: FindEntitiesByName finds the bare
// name and nothing by the prefixed one.
const prefabPrefix = "[PR#]"

// entity returns the live entity with handle, or nil when the handle was
// never issued or the entity has been removed.
func (idx *entityIndex) entity(handle uint32) *mapEntity {
	if idx == nil || handle < firstMapEntity || handle-firstMapEntity >= uint32(len(idx.order)) {
		return nil
	}
	return idx.order[handle-firstMapEntity]
}

// loadMapEntities sets the session's map entities from the first source that
// reads whole and holds one, and logs a source that exists but fails.
func (s *Sandbox) loadMapEntities() {
	// List the sources, nearest the mod first.
	if s.config.Map == "" {
		return
	}
	var sources []string
	for _, mod := range s.config.Mods {
		sources = append(sources, filepath.Join(mod, "maps", s.config.Map+".vpk"), filepath.Join(mod, DataDir, entityFixtureFile))
		if s.config.Fixtures != nil {
			if services := s.config.Fixtures(mod); services != "" {
				project := filepath.Dir(services)
				sources = append(sources, filepath.Join(project, "maps", s.config.Map+".vpk"), filepath.Join(project, DataDir, entityFixtureFile))
			}
		}
	}

	// Load each into its own index, so a source that fails partway leaves
	// nothing behind.
	for _, source := range sources {
		var idx *entityIndex
		var err error
		if filepath.Ext(source) == ".vpk" {
			idx, err = loadMapArchive(source, s.config.Map)
		} else {
			idx, err = loadEntityFixture(source)
		}
		switch {
		case os.IsNotExist(errors.Cause(err)):
		case err != nil:
			s.log("", "map entities: "+source+": "+err.Error())
		case len(idx.order) > 0:
			s.entities = idx
			s.log("", "map entities: loaded "+strconv.Itoa(len(idx.order))+" from "+source)
			return
		}
	}
}

// loadMapArchive reads the entities of mapName's entity lumps in the map
// archive at archivePath.
func loadMapArchive(archivePath, mapName string) (*entityIndex, error) {
	// Open the archive and list the world's lumps.
	archive, err := vpk.OpenArchive(archivePath)
	if err != nil {
		return nil, err
	}
	var lumps []string
	if world, err := entitylump.Data(archive.ReadFile, path.Join("maps", mapName, "world.vwrld_c")); err == nil {
		lumps = entitylump.Lumps(world)
	}
	if len(lumps) == 0 {
		lumps = []string{path.Join("maps", mapName, "entities", "default_ents.vents_c")}
	}

	// Walk every lump, refusing the archive if one does not read.
	idx := newEntityIndex()
	for _, lump := range lumps {
		err := entitylump.Walk(archive.ReadFile, lump, func(values map[string]any) {
			idx.add(&mapEntity{
				name:     textKey(values["targetname"]),
				class:    textKey(values["classname"]),
				position: vec3Of(values["origin"]),
				facing:   anglesOf(values["angles"]),
				keys:     values,
			})
		})
		if err != nil {
			return nil, errors.Wrap(err, lump)
		}
	}
	return idx, nil
}

// loadEntityFixture reads the EntityFixture at file.
func loadEntityFixture(file string) (*entityIndex, error) {
	// Read the fixture.
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	fixture := &EntityFixture{}
	if err := fixture.UnmarshalJSON(data); err != nil {
		return nil, err
	}

	// Index its entities, their names and classes readable as keyvalues as
	// in a lump.
	idx := newEntityIndex()
	for _, item := range fixture.GetEntities() {
		keys := map[string]any{"targetname": item.GetTargetname(), "classname": item.GetClassname()}
		for key, value := range item.GetKeyvalues() {
			keys[key] = value
		}
		idx.add(&mapEntity{
			name:     item.GetTargetname(),
			class:    item.GetClassname(),
			position: copyVec3(item.GetOrigin()),
			facing:   copyAngles(item.GetAngles()),
			keys:     keys,
		})
	}
	return idx, nil
}

// answerEntityCall handles lookups, field reads and writes, FireInput, and the
// calls that create, move, hide and remove an entity, a unit or a pickup. It
// returns nil for a method this file does not answer.
func (s *Sandbox) answerEntityCall(build *Build, call *wasm.Call) *wasm.Reply {
	// Answer the lookups from the index, including entities a mod created.
	idx := s.entities
	method := call.GetMethod()
	var response interface{ MarshalVT() ([]byte, error) }
	switch method {
	case "FindEntities":
		request := &entities.FindEntitiesRequest{}
		if request.UnmarshalVT(call.GetRequest()) != nil {
			return malformed(method)
		}
		response = &entities.EntitiesResponse{Entities: classHandles(idx, request.GetClassName())}
	case "FindEntitiesByName":
		request := &entities.FindEntitiesByNameRequest{}
		if request.UnmarshalVT(call.GetRequest()) != nil {
			return malformed(method)
		}
		response = &entities.EntitiesResponse{Entities: nameHandles(idx, request.GetName())}
	case "EntityPosition", "EntityName", "EntityClass":
		request := &entities.EntityRequest{}
		if request.UnmarshalVT(call.GetRequest()) != nil {
			return malformed(method)
		}
		entity := idx.entity(request.GetEntity())
		if entity == nil {
			return &wasm.Reply{Error: "no live entity has that handle"}
		}
		switch method {
		case "EntityPosition":
			response = &entities.EntityPositionResponse{Placement: &entities.EntityPlacement{
				Position: copyVec3(entity.position),
				Facing:   copyAngles(entity.facing),
			}}
		case "EntityName":
			response = &entities.EntityNameResponse{Name: entity.name}
		default:
			response = &entities.EntityClassResponse{Name: &entities.EntityClassName{DesignerName: entity.class}}
		}
	case "ReadField":
		request := &fields.ReadFieldRequest{}
		if request.UnmarshalVT(call.GetRequest()) != nil {
			return malformed(method)
		}
		value, err := idx.readField(request)
		if err != "" {
			return &wasm.Reply{Error: err}
		}
		response = &fields.FieldResponse{Value: value}
	case "ReadFieldList":
		request := &fields.ReadFieldRequest{}
		if request.UnmarshalVT(call.GetRequest()) != nil {
			return malformed(method)
		}
		list, err := idx.readFieldList(request)
		if err != "" {
			return &wasm.Reply{Error: err}
		}
		response = list
	case "WriteField":
		request := &fields.WriteFieldRequest{}
		if request.UnmarshalVT(call.GetRequest()) != nil {
			return malformed(method)
		}
		return s.writeField(build, request)
	case "WriteFieldList":
		request := &fields.WriteFieldListRequest{}
		if request.UnmarshalVT(call.GetRequest()) != nil {
			return malformed(method)
		}
		return s.writeFieldList(build, request)
	case "CreateEntity":
		request := &entities.EntityOptions{}
		if request.UnmarshalVT(call.GetRequest()) != nil {
			return malformed(method)
		}
		return s.createEntity(build, request)
	case "RemoveEntity":
		request := &entities.EntityRequest{}
		if request.UnmarshalVT(call.GetRequest()) != nil {
			return malformed(method)
		}
		return s.removeEntity(build, request.GetEntity())
	case "RemoveNpc":
		request := &npcs.NpcRequest{}
		if request.UnmarshalVT(call.GetRequest()) != nil {
			return malformed(method)
		}
		return s.removeEntity(build, request.GetNpc())
	case "RemovePickup", "PickupPresent":
		request := &entities.PickupRequest{}
		if request.UnmarshalVT(call.GetRequest()) != nil {
			return malformed(method)
		}
		if method == "PickupPresent" {
			return aliveReply(idx.entity(request.GetPickup()) != nil)
		}
		return s.removeEntity(build, request.GetPickup())
	case "SpawnNpc":
		request := &npcs.NpcOptions{}
		if request.UnmarshalVT(call.GetRequest()) != nil {
			return malformed(method)
		}
		return s.spawnNpc(build, request)
	case "CreatePickup":
		request := &entities.CreatePickupRequest{}
		if request.UnmarshalVT(call.GetRequest()) != nil {
			return malformed(method)
		}
		return s.createPickup(build, request)
	case "MoveEntity":
		request := &entities.MoveEntityRequest{}
		if request.UnmarshalVT(call.GetRequest()) != nil {
			return malformed(method)
		}
		if entity := idx.entity(request.GetEntity()); entity != nil {
			entity.move(request.GetPosition(), request.GetFacing())
		} else if request.GetEntity() >= firstMapEntity {
			return &wasm.Reply{Error: "no live entity has that handle"}
		}
		return &wasm.Reply{}
	case "MoveNpc":
		request := &npcs.MoveNpcRequest{}
		if request.UnmarshalVT(call.GetRequest()) != nil {
			return malformed(method)
		}
		entity := idx.entity(request.GetNpc())
		if entity != nil {
			entity.move(request.GetPosition(), request.GetFacing())
		}
		return aliveReply(entity != nil)
	case "SetEntityHidden":
		request := &entities.SetEntityHiddenRequest{}
		if request.UnmarshalVT(call.GetRequest()) != nil {
			return malformed(method)
		}
		return s.limitEntity(build, request.GetEntity(), nil)
	case "ShowEntityOnlyTo":
		request := &entities.ShowEntityOnlyToRequest{}
		if request.UnmarshalVT(call.GetRequest()) != nil {
			return malformed(method)
		}
		return s.limitEntity(build, request.GetEntity(), request.GetPlayers())
	case "ShowEntityToAll":
		request := &entities.EntityRequest{}
		if request.UnmarshalVT(call.GetRequest()) != nil {
			return malformed(method)
		}
		return s.limitEntity(build, request.GetEntity(), nil)
	case "FireInput":
		request := &entities.FireInputRequest{}
		if request.UnmarshalVT(call.GetRequest()) != nil {
			return malformed(method)
		}
		return s.fireInput(request)
	default:
		return nil
	}
	data, _ := response.MarshalVT()
	return &wasm.Reply{Response: data}
}

// classHandles returns the live entities of class, or none when the session
// has no index yet.
func classHandles(idx *entityIndex, class string) []uint32 {
	if idx == nil {
		return nil
	}
	return idx.byClass[class]
}

// nameHandles returns the live entities named name. An empty name matches
// nothing: every unnamed entity reads as empty, which names nothing.
func nameHandles(idx *entityIndex, name string) []uint32 {
	if idx == nil || name == "" {
		return nil
	}
	return idx.byName[name]
}

// malformed answers a request that does not decode.
func malformed(method string) *wasm.Reply {
	return &wasm.Reply{Error: "the " + method + " request is malformed"}
}

// readField reads a schema field from the keyvalue that stores it, or gives
// the reason it cannot, as the host words it.
func (idx *entityIndex) readField(request *fields.ReadFieldRequest) (*fields.FieldValue, string) {
	// Find the entity and the keyvalue. A dotted schema path names the
	// keyvalue by its last part.
	entity := idx.entity(request.GetEntity())
	if entity == nil {
		return nil, "no live entity has that handle"
	}
	if request.GetType() == fields.FieldType_FIELD_TYPE_UNKNOWN {
		return nil, "the field type is unknown"
	}
	field := leafName(request.GetField())
	if _, listed := entity.lists[field]; listed {
		return nil, "the value does not fit the field type"
	}
	raw, ok := keyValue(entity.keys, field)
	if !ok {
		raw, ok = keyValue(entity.keys, schemaKeyValues[field])
	}
	if !ok {
		return nil, "the map gives the entity no keyvalue for " + request.GetClassName() + "." + request.GetField()
	}

	// Read it as the type the mod asked for.
	value := fieldValue(raw, request.GetType())
	if value == nil {
		return nil, "the value does not fit the field type"
	}
	return value, ""
}

// readFieldList reads a list field WriteFieldList stored, or a keyvalue that
// is already a list, and gives the reason it cannot as the host words a
// missing field.
func (idx *entityIndex) readFieldList(request *fields.ReadFieldRequest) (*fields.FieldListResponse, string) {
	// Find the entity and the field. A dotted schema path names the field by
	// its last part, as ReadField does.
	entity := idx.entity(request.GetEntity())
	if entity == nil {
		return nil, "no live entity has that handle"
	}
	if request.GetType() == fields.FieldType_FIELD_TYPE_UNKNOWN {
		return nil, "the field type is unknown"
	}
	field := leafName(request.GetField())
	if list := entity.lists[field]; list != nil {
		if list.kind != request.GetType() {
			return nil, "the value does not fit the field type"
		}
		values := make([]*fields.FieldValue, len(list.values))
		for i, value := range list.values {
			values[i] = value.CloneVT()
		}
		return &fields.FieldListResponse{Values: values}, ""
	}

	// A lump may store the list as a keyvalue array.
	raw, ok := keyValue(entity.keys, field)
	if !ok {
		raw, ok = keyValue(entity.keys, schemaKeyValues[field])
	}
	if !ok {
		return nil, "the map gives the entity no keyvalue for " + request.GetClassName() + "." + request.GetField()
	}
	items, listed := raw.([]any)
	if !listed {
		return nil, "the value does not fit the field type"
	}
	values := make([]*fields.FieldValue, 0, len(items))
	for _, item := range items {
		value := fieldValue(item, request.GetType())
		if value == nil {
			return nil, "the value does not fit the field type"
		}
		values = append(values, value)
	}
	return &fields.FieldListResponse{Values: values}, ""
}

// leafName is the field a dotted schema path names, or the field itself.
func leafName(field string) string {
	if dot := strings.LastIndexByte(field, '.'); dot >= 0 {
		return field[dot+1:]
	}
	return field
}

// keyValue returns the keyvalue named name, matched without case as Hammer
// matches keys.
func keyValue(keys map[string]any, name string) (any, bool) {
	if name == "" {
		return nil, false
	}
	if value, ok := keys[name]; ok {
		return value, true
	}
	for key, value := range keys {
		if strings.EqualFold(key, name) {
			return value, true
		}
	}
	return nil, false
}

// fieldValue reads a keyvalue as kind, or returns nil when it does not fit.
func fieldValue(raw any, kind fields.FieldType) *fields.FieldValue {
	switch kind {
	case fields.FieldType_FIELD_TYPE_BOOL:
		if text, ok := raw.(string); ok {
			if flag, err := strconv.ParseBool(strings.TrimSpace(text)); err == nil {
				return &fields.FieldValue{Value: &fields.FieldValue_Boolean{Boolean: flag}}
			}
		}
		return &fields.FieldValue{Value: &fields.FieldValue_Boolean{Boolean: entitylump.Number(raw) != 0}}
	case fields.FieldType_FIELD_TYPE_STRING:
		if text, ok := raw.(string); ok {
			return &fields.FieldValue{Value: &fields.FieldValue_Text{Text: text}}
		}
		return nil
	case fields.FieldType_FIELD_TYPE_VECTOR:
		x, y, z, ok := threeNumbers(raw)
		if !ok {
			return nil
		}
		return &fields.FieldValue{Value: &fields.FieldValue_Vector{Vector: &geometry.Vec3{X: x, Y: y, Z: z}}}
	case fields.FieldType_FIELD_TYPE_INT64, fields.FieldType_FIELD_TYPE_UINT64:
		return &fields.FieldValue{Value: &fields.FieldValue_Integer{Integer: int64(entitylump.Number(raw))}}
	default:
		return &fields.FieldValue{Value: &fields.FieldValue_Number{Number: entitylump.Number(raw)}}
	}
}

// textKey returns a keyvalue that is text, or empty.
func textKey(value any) string {
	text, _ := value.(string)
	return text
}

// vec3Of reads a lump's position, or the origin when it is missing.
func vec3Of(value any) *geometry.Vec3 {
	x, y, z, _ := threeNumbers(value)
	return &geometry.Vec3{X: x, Y: y, Z: z}
}

// anglesOf reads a lump's pitch, yaw and roll, or none when they are missing.
func anglesOf(value any) *geometry.EulerAngles {
	pitch, yaw, roll, _ := threeNumbers(value)
	return &geometry.EulerAngles{Pitch: pitch, Yaw: yaw, Roll: roll}
}

// threeNumbers reads a vector keyvalue: a decoded array, or text such as
// "0 90 0", as Hammer writes vectors.
func threeNumbers(value any) (x, y, z float64, ok bool) {
	var parts []any
	switch v := value.(type) {
	case string:
		for _, field := range strings.Fields(v) {
			parts = append(parts, field)
		}
	case []any:
		parts = v
	}
	if len(parts) < 3 {
		return 0, 0, 0, false
	}
	return entitylump.Number(parts[0]), entitylump.Number(parts[1]), entitylump.Number(parts[2]), true
}

// refuseEntityClass returns why a mod may not create, or send inputs to, an
// entity of designer, or empty when it may. It and the three refusals after
// it copy the host's entity rules in src/wasm/entity_rules.cc, lists and
// wording, and change only with them: the refused classes run console lines
// or load entities and scripts that no check of the mod's calls sees.
func refuseEntityClass(designer string) string {
	name := strings.ToLower(designer)
	switch name {
	case "point_servercommand", "point_clientcommand", "point_broadcastclientcommand",
		"point_commentary_node", "logic_script", "point_prefab":
		return name + " runs console lines or loads entities past a mod's checks, which a mod may not use"
	default:
		return ""
	}
}

// refuseKeyValue returns why a mod may not set the spawn key value key, in
// any case, or empty when it may.
func refuseKeyValue(key string) string {
	name := strings.ToLower(key)
	switch name {
	case "vscripts", "precommands", "postcommands":
		return "key value " + name + " names a console line or a script, which a mod may not set"
	default:
		if strings.HasSuffix(name, "_script_func") {
			return "key value " + name + " names a console line or a script, which a mod may not set"
		}
		return ""
	}
}

// refuseField returns why a mod may not write the schema field field, in any
// case, or empty when it may.
func refuseField(field string) string {
	switch strings.ToLower(field) {
	case "m_iszprivatevscripts", "m_iszprecommands", "m_iszpostcommands":
		return "field " + field + " names a console line or a script, which a mod may not write"
	default:
		return ""
	}
}

// refuseInput returns why a mod may not send input to any entity, in any
// case, or empty when it may.
func refuseInput(input string) string {
	name := strings.ToLower(input)
	switch name {
	case "addoutput", "runscriptcode", "runscriptfile", "callscriptfunction",
		"callprivatescriptfunction", "callglobalscriptfunction":
		return "input " + name + " rewires an entity or runs a script, which a mod may not send"
	default:
		return ""
	}
}

// liveEntities returns the session index, creating an empty one when the map
// contributed nothing.
func (s *Sandbox) liveEntities() *entityIndex {
	if s.entities == nil {
		s.entities = newEntityIndex()
	}
	return s.entities
}

// createEntity allocates a handle and indexes the entity by its designer name
// and targetname, with the placement and keyvalues the request gives.
func (s *Sandbox) createEntity(build *Build, request *entities.EntityOptions) *wasm.Reply {
	// Refuse a class that runs console lines, then key values the host
	// refuses, before the entity exists.
	designer := request.GetDesignerName()
	if reason := refuseEntityClass(designer); reason != "" {
		return &wasm.Reply{Error: reason}
	}
	addon := contentAddon(build)
	type storedKey struct {
		key string
		raw any
	}
	var pairs []storedKey
	for _, pair := range request.GetKeyValues() {
		if reason := refuseKeyValue(pair.GetKey()); reason != "" {
			return &wasm.Reply{Error: reason}
		}
		raw, ok := rawOfEntity(pair.GetValue())
		if !ok {
			return &wasm.Reply{Error: "key value " + pair.GetKey() + " has no value"}
		}
		if text, isText := raw.(string); isText {
			raw = withAddon(text, addon)
		}
		pairs = append(pairs, storedKey{pair.GetKey(), raw})
	}

	// Refuse a spawn the game would reject, then record the entity.
	if designer == "" {
		return &wasm.Reply{Error: "an entity needs a designer name"}
	}
	if !finitePlacement(request.GetPosition(), request.GetFacing()) {
		return &wasm.Reply{Error: "entity placement is nonfinite"}
	}
	entity := &mapEntity{
		class:    designer,
		position: copyVec3(request.GetPosition()),
		facing:   copyAngles(request.GetFacing()),
		keys: map[string]any{
			"classname":  designer,
			"teamnumber": float64(request.GetTeam()),
		},
	}
	for _, pair := range pairs {
		entity.apply(pair.key, pair.raw)
	}

	// Write the fields the host writes before spawn. A failure leaves no
	// entity behind.
	for _, write := range request.GetFields() {
		if reason := refuseField(write.GetField()); reason != "" {
			return &wasm.Reply{Error: reason}
		}
		raw, reason := prepareField(write.GetType(), write.GetValue(), addon)
		if reason != "" {
			return &wasm.Reply{Error: reason}
		}
		entity.apply(write.GetField(), raw)
	}
	// A key or field can rename the class onto one the host refuses. That
	// spawn is rejected whole, so the index never holds it.
	if reason := refuseEntityClass(entity.class); reason != "" {
		return &wasm.Reply{Error: reason}
	}
	handle := s.placeEntity(build, placedEntity, entity)
	data, _ := (&entities.EntityResponse{Entity: handle}).MarshalVT()
	return &wasm.Reply{Response: data}
}

// spawnNpc indexes a unit where the request puts it. The sandbox does not run
// units, so ReadNpc finds none of them.
func (s *Sandbox) spawnNpc(build *Build, request *npcs.NpcOptions) *wasm.Reply {
	reply := s.createEntity(build, &entities.EntityOptions{
		DesignerName: request.GetClassName(),
		Subclass:     request.GetUnit(),
		Team:         request.GetTeam(),
		Position:     request.GetPosition(),
		Facing:       request.GetFacing(),
		Fields:       request.GetFields(),
	})
	if reply.GetError() != "" {
		return reply
	}
	created := &entities.EntityResponse{}
	_ = created.UnmarshalVT(reply.GetResponse())
	data, _ := (&npcs.NpcResponse{Npc: created.GetEntity()}).MarshalVT()
	return &wasm.Reply{Response: data}
}

// createPickup indexes a pickup, which no one collects here.
func (s *Sandbox) createPickup(build *Build, request *entities.CreatePickupRequest) *wasm.Reply {
	class := "citadel_item_pickup"
	if request.GetKind() == entities.PickupKind_PICKUP_KIND_URN {
		class = "citadel_item_pickup_idol"
	}
	reply := s.createEntity(build, &entities.EntityOptions{DesignerName: class, Position: request.GetPosition()})
	if reply.GetError() != "" {
		return reply
	}
	created := &entities.EntityResponse{}
	_ = created.UnmarshalVT(reply.GetResponse())
	data, _ := (&entities.PickupResponse{Pickup: created.GetEntity()}).MarshalVT()
	return &wasm.Reply{Response: data}
}

// removeEntity takes an entity the calling mod made out of the index. Any
// other entity, including one already removed and one another mod made, is
// refused.
func (s *Sandbox) removeEntity(build *Build, handle uint32) *wasm.Reply {
	if _, ok := s.worldOf(build).placed[handle]; !ok {
		return &wasm.Reply{Error: "the mod did not create the entity"}
	}
	return aliveReply(s.removePlaced(build, handle))
}

// removePlaced takes an entity the mod made out of its table and the index,
// and reports whether it was live. The handle is not reused.
func (s *Sandbox) removePlaced(build *Build, handle uint32) bool {
	delete(s.worldOf(build).placed, handle)
	return s.entities.drop(handle) != nil
}

// limitEntity answers a call that hides an entity from players or shows it to
// them. The one player here plays no client that would draw it, so the call
// only checks that the mod made the entity and that every slot is a player's.
func (s *Sandbox) limitEntity(build *Build, handle uint32, players []int32) *wasm.Reply {
	if _, ok := s.worldOf(build).placed[handle]; !ok {
		return &wasm.Reply{Error: "the mod did not create the entity"}
	}
	for _, slot := range players {
		if slot < 0 || slot >= hostPlayerSlots {
			return &wasm.Reply{Error: "player slot out of range"}
		}
	}
	return &wasm.Reply{}
}

// hostPlayerSlots is how many player slots a server addresses, past those the
// sandbox seats.
const hostPlayerSlots = 64

// move places the entity and turns it, keeping either one that is nil.
func (entity *mapEntity) move(position *geometry.Vec3, facing *geometry.EulerAngles) {
	if position != nil {
		entity.position = copyVec3(position)
	}
	if facing != nil {
		entity.facing = copyAngles(facing)
	}
	entity.placeKeys()
}

// fireInput delivers an input to a live entity. Kill and KillHierarchy take
// it out of the index; any other accepted input leaves it in place. A gone
// entity answers not alive, as the host's world does.
func (s *Sandbox) fireInput(request *entities.FireInputRequest) *wasm.Reply {
	if reason := refuseInput(request.GetInput()); reason != "" {
		return &wasm.Reply{Error: reason}
	}
	entity := s.entities.entity(request.GetEntity())
	if entity == nil {
		return aliveReply(false)
	}
	if reason := refuseEntityClass(entity.class); reason != "" {
		return &wasm.Reply{Error: reason}
	}
	if killing(request.GetInput()) {
		s.entities.drop(request.GetEntity())
	}
	return aliveReply(true)
}

// killing reports whether input removes the entity, in any case, as Source
// matches input names.
func killing(input string) bool {
	switch strings.ToLower(input) {
	case "kill", "killhierarchy":
		return true
	default:
		return false
	}
}

// drop removes handle from the name and class indexes and leaves its slot
// empty. It returns the entity that was there, or nil when it was already
// gone.
func (idx *entityIndex) drop(handle uint32) *mapEntity {
	entity := idx.entity(handle)
	if entity == nil {
		return nil
	}
	idx.reindexName(handle, entity.name, "")
	idx.reindexClass(handle, entity.class, "")
	idx.order[handle-firstMapEntity] = nil
	return entity
}

// put returns an entity drop took to its handle and indexes it again. The
// slot is still empty, because handles are never reused.
func (idx *entityIndex) put(handle uint32, entity *mapEntity) {
	idx.order[handle-firstMapEntity] = entity
	idx.reindexName(handle, "", entity.name)
	idx.reindexClass(handle, "", entity.class)
}

// writeField stores one schema field on a live entity. A targetname write
// re-indexes it, and a placement write moves it.
func (s *Sandbox) writeField(build *Build, request *fields.WriteFieldRequest) *wasm.Reply {
	// Refuse a script field before looking the entity up, as the host does.
	if reason := refuseField(request.GetField()); reason != "" {
		return &wasm.Reply{Error: reason}
	}
	entity := s.entities.entity(request.GetEntity())
	if entity == nil {
		return &wasm.Reply{Error: "no live entity has that handle"}
	}
	raw, reason := prepareField(request.GetType(), request.GetValue(), contentAddon(build))
	if reason != "" {
		return &wasm.Reply{Error: reason}
	}
	leaf := leafName(request.GetField())
	if isOneOf(leaf, schemaKeyValues[leaf], "classname") {
		if text, ok := raw.(string); ok {
			if reason := refuseEntityClass(text); reason != "" {
				return &wasm.Reply{Error: reason}
			}
		}
	}

	// Store it, then move the name and class indexes when those changed. A
	// scalar replaces a list stored under the same field.
	oldName, oldClass := entity.apply(request.GetField(), raw)
	s.entities.reindex(request.GetEntity(), entity, oldName, oldClass)
	delete(entity.lists, leaf)
	return &wasm.Reply{}
}

// writeFieldList replaces one list field, such as m_TargetEntities, so
// ReadFieldList returns the same elements.
func (s *Sandbox) writeFieldList(build *Build, request *fields.WriteFieldListRequest) *wasm.Reply {
	if reason := refuseField(request.GetField()); reason != "" {
		return &wasm.Reply{Error: reason}
	}
	entity := s.entities.entity(request.GetEntity())
	if entity == nil {
		return &wasm.Reply{Error: "no live entity has that handle"}
	}
	if request.GetType() == fields.FieldType_FIELD_TYPE_UNKNOWN {
		return &wasm.Reply{Error: "the field type is unknown"}
	}

	// Check every element before replacing the list, so a bad element leaves
	// the previous one in place.
	addon := contentAddon(build)
	stored := make([]*fields.FieldValue, 0, len(request.GetValues()))
	for _, value := range request.GetValues() {
		raw, reason := prepareField(request.GetType(), value, addon)
		if reason != "" {
			return &wasm.Reply{Error: reason}
		}
		if request.GetType() == fields.FieldType_FIELD_TYPE_STRING {
			text, _ := raw.(string)
			value = &fields.FieldValue{Value: &fields.FieldValue_Text{Text: text}}
		} else {
			value = value.CloneVT()
		}
		stored = append(stored, value)
	}
	if entity.lists == nil {
		entity.lists = map[string]*fieldList{}
	}
	entity.lists[leafName(request.GetField())] = &fieldList{kind: request.GetType(), values: stored}
	return &wasm.Reply{}
}

// prepareField checks that value fits kind and expands {addon} in a string,
// or gives the reason it does not fit.
func prepareField(kind fields.FieldType, value *fields.FieldValue, addon string) (any, string) {
	if kind == fields.FieldType_FIELD_TYPE_UNKNOWN {
		return nil, "the field type is unknown"
	}
	raw, ok := rawOfField(value)
	if !ok || fieldValue(raw, kind) == nil {
		return nil, "the value does not fit the field type"
	}
	if text, isText := raw.(string); isText && kind == fields.FieldType_FIELD_TYPE_STRING {
		raw = withAddon(text, addon)
	}
	return raw, ""
}

// apply stores raw under field, and under the keyvalue that field reads as.
// A targetname or classname changes the entity's identity; an origin or
// angles changes its placement. It returns the name and class from before
// the write, so the index can move the entity.
func (entity *mapEntity) apply(field string, raw any) (oldName, oldClass string) {
	oldName, oldClass = entity.name, entity.class
	if entity.keys == nil {
		entity.keys = map[string]any{}
	}
	leaf := leafName(field)
	mapped := schemaKeyValues[leaf]
	stored := raw
	if isOneOf(leaf, mapped, "targetname") {
		if text, ok := raw.(string); ok {
			stored = presentName(text)
			entity.name = stored.(string)
		}
	} else if isOneOf(leaf, mapped, "classname") {
		if text, ok := raw.(string); ok && text != "" {
			stored = text
			entity.class = text
		}
	}
	entity.keys[leaf] = stored
	if mapped != "" && !strings.EqualFold(mapped, leaf) {
		entity.keys[mapped] = stored
	}
	if isOneOf(leaf, mapped, "origin", "m_vecAbsOrigin", "m_vecOrigin") {
		if placed, ok := placedVec(stored); ok {
			entity.position = placed
			entity.keys["origin"] = []any{placed.X, placed.Y, placed.Z}
		}
	} else if isOneOf(leaf, mapped, "angles", "m_angAbsRotation", "m_angRotation") {
		if placed, ok := placedAngles(stored); ok {
			entity.facing = placed
			entity.keys["angles"] = []any{placed.Pitch, placed.Yaw, placed.Roll}
		}
	}
	return oldName, oldClass
}

// placeKeys records the entity's placement as origin and angles keyvalues,
// so ReadField sees the same place as EntityPosition.
func (entity *mapEntity) placeKeys() {
	if entity.keys == nil {
		entity.keys = map[string]any{}
	}
	if entity.position == nil {
		entity.position = &geometry.Vec3{}
	}
	if entity.facing == nil {
		entity.facing = &geometry.EulerAngles{}
	}
	entity.keys["origin"] = []any{entity.position.X, entity.position.Y, entity.position.Z}
	entity.keys["angles"] = []any{entity.facing.Pitch, entity.facing.Yaw, entity.facing.Roll}
}

// reindex moves handle from its previous name and class to the ones entity
// now has.
func (idx *entityIndex) reindex(handle uint32, entity *mapEntity, oldName, oldClass string) {
	if idx == nil || entity == nil {
		return
	}
	idx.reindexName(handle, oldName, entity.name)
	idx.reindexClass(handle, oldClass, entity.class)
}

// reindexName moves handle from the targetname from to to; an empty name is
// not indexed.
func (idx *entityIndex) reindexName(handle uint32, from, to string) {
	if from == to {
		return
	}
	if from != "" {
		left := dropHandle(idx.byName[from], handle)
		if len(left) == 0 {
			delete(idx.byName, from)
		} else {
			idx.byName[from] = left
		}
	}
	if to != "" {
		idx.byName[to] = append(idx.byName[to], handle)
	}
}

// reindexClass moves handle from the designer class from to to; an empty
// class is not indexed.
func (idx *entityIndex) reindexClass(handle uint32, from, to string) {
	if from == to {
		return
	}
	if from != "" {
		left := dropHandle(idx.byClass[from], handle)
		if len(left) == 0 {
			delete(idx.byClass, from)
		} else {
			idx.byClass[from] = left
		}
	}
	if to != "" {
		idx.byClass[to] = append(idx.byClass[to], handle)
	}
}

// dropHandle returns handles without one occurrence of handle.
func dropHandle(handles []uint32, handle uint32) []uint32 {
	for i, candidate := range handles {
		if candidate == handle {
			return append(handles[:i], handles[i+1:]...)
		}
	}
	return handles
}

// isOneOf reports whether field, or the keyvalue mapped it reads as, is one
// of names, without case.
func isOneOf(field, mapped string, names ...string) bool {
	for _, name := range names {
		if strings.EqualFold(field, name) || strings.EqualFold(mapped, name) {
			return true
		}
	}
	return false
}

// placedVec reads a stored origin as a position.
func placedVec(value any) (*geometry.Vec3, bool) {
	x, y, z, ok := threeNumbers(value)
	if !ok {
		return nil, false
	}
	return &geometry.Vec3{X: x, Y: y, Z: z}, true
}

// placedAngles reads stored angles as a facing.
func placedAngles(value any) (*geometry.EulerAngles, bool) {
	pitch, yaw, roll, ok := threeNumbers(value)
	if !ok {
		return nil, false
	}
	return &geometry.EulerAngles{Pitch: pitch, Yaw: yaw, Roll: roll}, true
}

// contentAddon is the mod's content addon, which {addon} expands to: the
// manifest's own name, or slug-version when it names none.
func contentAddon(build *Build) string {
	if build == nil || build.Manifest == nil {
		return ""
	}
	if addon := build.Manifest.GetContentAddon(); addon != "" {
		return addon
	}
	return build.Manifest.GetSlug() + "-" + build.Manifest.GetVersion()
}

// withAddon returns text with each {addon} replaced by addon. An empty addon
// leaves the token in place, as the host does.
func withAddon(text, addon string) string {
	if addon == "" || !strings.Contains(text, "{addon}") {
		return text
	}
	return strings.ReplaceAll(text, "{addon}", addon)
}

// finitePlacement reports whether the host would place an entity at
// position and facing; an omitted one places at zero.
func finitePlacement(position *geometry.Vec3, facing *geometry.EulerAngles) bool {
	return finiteVec(position) && finiteAngles(facing)
}

// finiteVec reports whether each coordinate of v places an entity.
func finiteVec(v *geometry.Vec3) bool {
	if v == nil {
		return true
	}
	return finite(v.GetX()) && finite(v.GetY()) && finite(v.GetZ())
}

// finiteAngles reports whether each angle of a places an entity.
func finiteAngles(a *geometry.EulerAngles) bool {
	if a == nil {
		return true
	}
	return finite(a.GetPitch()) && finite(a.GetYaw()) && finite(a.GetRoll())
}

// finite reports whether v places an entity. The host places entities in
// float32, so a number past float32's range is nonfinite there too.
func finite(v float64) bool {
	placed := float64(float32(v))
	return !math.IsNaN(placed) && !math.IsInf(placed, 0)
}

// rawOfField reads a schema field value as a keyvalue fieldValue can read
// back, or reports that it holds nothing.
func rawOfField(value *fields.FieldValue) (any, bool) {
	if value == nil {
		return nil, false
	}
	switch v := value.GetValue().(type) {
	case *fields.FieldValue_Boolean:
		return v.Boolean, true
	case *fields.FieldValue_Number:
		return v.Number, true
	case *fields.FieldValue_Integer:
		return v.Integer, true
	case *fields.FieldValue_Text:
		return v.Text, true
	case *fields.FieldValue_Vector:
		if v.Vector == nil {
			return nil, false
		}
		return []any{v.Vector.GetX(), v.Vector.GetY(), v.Vector.GetZ()}, true
	default:
		return nil, false
	}
}

// rawOfEntity reads a spawn key value the same way, or reports that the pair
// has no value.
func rawOfEntity(value *entities.EntityValue) (any, bool) {
	if value == nil {
		return nil, false
	}
	switch v := value.GetValue().(type) {
	case *entities.EntityValue_Boolean:
		return v.Boolean, true
	case *entities.EntityValue_Integer:
		return int64(v.Integer), true
	case *entities.EntityValue_Number:
		return float64(v.Number), true
	case *entities.EntityValue_Text:
		return v.Text, true
	case *entities.EntityValue_Vector:
		if v.Vector == nil {
			return nil, false
		}
		return []any{v.Vector.GetX(), v.Vector.GetY(), v.Vector.GetZ()}, true
	case *entities.EntityValue_Color:
		return int64(v.Color), true
	default:
		return nil, false
	}
}

// aliveReply answers whether the entity a call acted on is still there.
func aliveReply(alive bool) *wasm.Reply {
	data, _ := (&entities.AliveResponse{Alive: alive}).MarshalVT()
	return &wasm.Reply{Response: data}
}
