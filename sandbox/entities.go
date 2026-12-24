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
// CreateEntity, RemoveEntity, WriteField and WriteFieldList then change that
// index the way the host's world does for a mod. A created entity is findable
// by its designer name and targetname, a field write is what ReadField reads
// back, and a list such as m_TargetEntities round-trips through ReadFieldList.

import (
	"math"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/pkg/errors"

	"github.com/paralin/modlock/internal/rules"
	"github.com/paralin/modlock/source2/entitylump"
	"github.com/paralin/modlock/source2/vpk"
	"github.com/paralin/modlock/src/geometry"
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

// move updates the entity's position and facing when given and refreshes its
// origin/angles keyvalues.
func (e *mapEntity) move(position *geometry.Vec3, facing *geometry.EulerAngles) {
	if position != nil {
		e.position = copyVec3(position)
	}
	if facing != nil {
		e.facing = copyAngles(facing)
	}
	e.placeKeys()
}

// fieldList is one list field, stored as ReadFieldList returns it.
type fieldList struct {
	kind   fields.FieldType
	values []*fields.FieldValue
}

// handleIndex lists the live entities of each name, or of each class.
type handleIndex map[string][]uint32

// move moves handle from the entry from to the entry to; an empty name or
// class has no entry.
func (index handleIndex) move(handle uint32, from, to string) {
	// Keep the place of one that did not change.
	if from == to {
		return
	}

	// Take it out of its old entry and add it to the new one.
	if from != "" {
		index[from] = slices.DeleteFunc(index[from], func(held uint32) bool { return held == handle })
	}
	if to != "" {
		index[to] = append(index[to], handle)
	}
}

// entityIndex holds one session's entities under stable handles, addressed
// by handle, targetname or designer class. A removed entity leaves a hole;
// later creates do not reuse its handle.
type entityIndex struct {
	// order holds the entities by handle, from firstMapEntity. A nil slot is
	// a handle that was removed.
	order []*mapEntity
	// byName lists the live handles of each targetname.
	byName handleIndex
	// byClass lists the live handles of each designer class.
	byClass handleIndex
}

// newEntityIndex returns an index holding no entities.
func newEntityIndex() *entityIndex {
	return &entityIndex{byName: handleIndex{}, byClass: handleIndex{}}
}

// add records entity under the next handle and returns that handle.
func (idx *entityIndex) add(entity *mapEntity) uint32 {
	// Present the name as the game does, without its prefab prefix.
	if name := presentName(entity.name); name != entity.name {
		entity.name = name
		entity.keys["targetname"] = name
	}

	// Index it under its new handle.
	idx.order = append(idx.order, nil)
	handle := firstMapEntity + uint32(len(idx.order)) - 1
	idx.put(handle, entity)
	return handle
}

// put holds entity under handle, an empty slot, and indexes it. A reload that
// fails puts back what drop took, since handles are never reused.
func (idx *entityIndex) put(handle uint32, entity *mapEntity) {
	idx.order[handle-firstMapEntity] = entity
	idx.byName.move(handle, "", entity.name)
	idx.byClass.move(handle, "", entity.class)
}

// drop takes handle out of the index and leaves its slot empty. It returns
// the entity that was there, or nil when it was already gone.
func (idx *entityIndex) drop(handle uint32) *mapEntity {
	entity := idx.entity(handle)
	if entity != nil {
		idx.byName.move(handle, entity.name, "")
		idx.byClass.move(handle, entity.class, "")
		idx.order[handle-firstMapEntity] = nil
	}
	return entity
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
	if handle < firstMapEntity || handle-firstMapEntity >= uint32(len(idx.order)) {
		return nil
	}
	return idx.order[handle-firstMapEntity]
}

// live returns the live entity with handle, or the host's error.
func (idx *entityIndex) live(handle uint32) (*mapEntity, error) {
	if entity := idx.entity(handle); entity != nil {
		return entity, nil
	}
	return nil, errors.New("no live entity has that handle")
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
			// Read a missing name or place as empty.
			name, _ := values["targetname"].(string)
			class, _ := values["classname"].(string)
			position, _ := vec3Of(values["origin"])
			facing, _ := anglesOf(values["angles"])
			idx.add(&mapEntity{name: name, class: class, position: position, facing: facing, keys: values})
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

// errFieldType refuses a value the mod reads or writes as another type.
var errFieldType = errors.New("the value does not fit the field type")

// field finds what a read names: the entity, the field's leaf name and the
// keyvalue that stores it, whose ok is false when the map gives none.
func (idx *entityIndex) field(request *fields.ReadFieldRequest) (entity *mapEntity, leaf string, raw any, ok bool, err error) {
	// Find the entity; a type the host does not know reads nothing.
	if entity, err = idx.live(request.GetEntity()); err != nil {
		return nil, "", nil, false, err
	}
	if request.GetType() == fields.FieldType_FIELD_TYPE_UNKNOWN {
		return nil, "", nil, false, errUnknownType
	}

	// Find the keyvalue by the field's own name, then by the name maps use.
	leaf = leafName(request.GetField())
	if raw, ok = keyValue(entity.keys, leaf); !ok {
		raw, ok = keyValue(entity.keys, schemaKeyValues[leaf])
	}
	return entity, leaf, raw, ok, nil
}

// errUnknownType refuses a field type the host does not know.
var errUnknownType = errors.New("the field type is unknown")

// noKeyValue is the error for a field the map gives the entity no value for.
func noKeyValue(request *fields.ReadFieldRequest) error {
	return errors.Errorf("the map gives the entity no keyvalue for %s.%s", request.GetClassName(), request.GetField())
}

// readField reads a schema field from the keyvalue that stores it, or gives
// the reason it cannot, as the host words it.
func (idx *entityIndex) readField(request *fields.ReadFieldRequest) (message, error) {
	// Find the keyvalue; a list does not read as one value.
	entity, leaf, raw, ok, err := idx.field(request)
	if err != nil {
		return nil, err
	}
	if entity.lists[leaf] != nil {
		return nil, errFieldType
	}
	if !ok {
		return nil, noKeyValue(request)
	}

	// Read it as the type the mod asked for.
	value := fieldValue(raw, request.GetType())
	if value == nil {
		return nil, errFieldType
	}
	return &fields.FieldResponse{Value: value}, nil
}

// readFieldList reads a list field WriteFieldList stored, or a keyvalue that
// is already a list, and gives the reason it cannot as the host words a
// missing field.
func (idx *entityIndex) readFieldList(request *fields.ReadFieldRequest) (message, error) {
	// Return a stored list as the type it was written with.
	entity, leaf, raw, ok, err := idx.field(request)
	if err != nil {
		return nil, err
	}
	if list := entity.lists[leaf]; list != nil {
		if list.kind != request.GetType() {
			return nil, errFieldType
		}
		return &fields.FieldListResponse{Values: list.values}, nil
	}
	if !ok {
		return nil, noKeyValue(request)
	}

	// A lump may store the list as a keyvalue array.
	items, listed := raw.([]any)
	if !listed {
		return nil, errFieldType
	}
	response := &fields.FieldListResponse{}
	for _, item := range items {
		value := fieldValue(item, request.GetType())
		if value == nil {
			return nil, errFieldType
		}
		response.Values = append(response.Values, value)
	}
	return response, nil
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
		vector, ok := vec3Of(raw)
		if !ok {
			return nil
		}
		return &fields.FieldValue{Value: &fields.FieldValue_Vector{Vector: vector}}
	case fields.FieldType_FIELD_TYPE_INT64, fields.FieldType_FIELD_TYPE_UINT64:
		return &fields.FieldValue{Value: &fields.FieldValue_Integer{Integer: int64(entitylump.Number(raw))}}
	default:
		return &fields.FieldValue{Value: &fields.FieldValue_Number{Number: entitylump.Number(raw)}}
	}
}

// vec3Of reads a stored position, or the origin and false when it is not one.
func vec3Of(value any) (*geometry.Vec3, bool) {
	x, y, z, ok := threeNumbers(value)
	return &geometry.Vec3{X: x, Y: y, Z: z}, ok
}

// anglesOf reads a stored pitch, yaw and roll, or none and false when it is
// not one.
func anglesOf(value any) (*geometry.EulerAngles, bool) {
	pitch, yaw, roll, ok := threeNumbers(value)
	return &geometry.EulerAngles{Pitch: pitch, Yaw: yaw, Roll: roll}, ok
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

// createEntity allocates a handle and indexes the entity by its designer name
// and targetname, with the placement and keyvalues the request gives.
func (s *Sandbox) createEntity(from *caller, request *entities.EntityOptions) (message, error) {
	// Refuse a class that runs console lines, then key values the host
	// refuses, before the entity exists.
	designer, addon := request.GetDesignerName(), contentAddon(from.build)
	if err := rules.RefuseEntityClass(designer); err != nil {
		return nil, err
	}
	raws := make([]any, len(request.GetKeyValues()))
	for i, pair := range request.GetKeyValues() {
		if err := rules.RefuseKeyValue(pair.GetKey()); err != nil {
			return nil, err
		}
		if raws[i] = rawOfEntity(pair.GetValue()); raws[i] == nil {
			return nil, errors.New("key value " + pair.GetKey() + " has no value")
		}
		if text, ok := raws[i].(string); ok {
			raws[i] = withAddon(text, addon)
		}
	}

	// Refuse a spawn the game would reject, then record the entity.
	if designer == "" {
		return nil, errors.New("an entity needs a designer name")
	}
	if err := checkPlacement(request.GetPosition(), request.GetFacing()); err != nil {
		return nil, err
	}
	entity := &mapEntity{
		class:    designer,
		position: copyVec3(request.GetPosition()),
		facing:   copyAngles(request.GetFacing()),
		keys:     map[string]any{"classname": designer, "teamnumber": float64(request.GetTeam())},
	}
	for i, pair := range request.GetKeyValues() {
		entity.apply(pair.GetKey(), raws[i])
	}

	// Write the fields the host writes before spawn. A failure leaves no
	// entity behind.
	for _, write := range request.GetFields() {
		if err := rules.RefuseField(write.GetField()); err != nil {
			return nil, err
		}
		raw, err := prepareField(write.GetType(), write.GetValue(), addon)
		if err != nil {
			return nil, err
		}
		entity.apply(write.GetField(), raw)
	}

	// A key or field can rename the class onto one the host refuses. That
	// spawn is rejected whole, so the index never holds it.
	if err := rules.RefuseEntityClass(entity.class); err != nil {
		return nil, err
	}
	handle := s.placeEntity(from, placedEntity, entity)
	return &entities.EntityResponse{Entity: handle}, nil
}

// spawnNpc indexes a unit where the request puts it.
func (s *Sandbox) spawnNpc(from *caller, request *npcs.NpcOptions) (message, error) {
	reply, err := s.createEntity(from, &entities.EntityOptions{
		DesignerName: request.GetClassName(),
		Subclass:     request.GetUnit(),
		Team:         request.GetTeam(),
		Position:     request.GetPosition(),
		Facing:       request.GetFacing(),
		Fields:       request.GetFields(),
	})
	if err != nil {
		return nil, err
	}
	return &npcs.NpcResponse{Npc: reply.(*entities.EntityResponse).GetEntity()}, nil
}

// createPickup indexes a pickup where the request puts it.
func (s *Sandbox) createPickup(from *caller, request *entities.CreatePickupRequest) (message, error) {
	class := "citadel_item_pickup"
	subclass := "movement_powerup_pickup"
	if request.GetKind() == entities.PickupKind_PICKUP_KIND_URN {
		class = "citadel_item_pickup_idol"
		subclass = "citadel_item_pickup_idol"
	}
	reply, err := s.createEntity(from, &entities.EntityOptions{
		DesignerName: class,
		Subclass:     subclass,
		Position:     request.GetPosition(),
	})
	if err != nil {
		return nil, err
	}
	return &entities.PickupResponse{Pickup: reply.(*entities.EntityResponse).GetEntity()}, nil
}

// pickupPresent reports whether the pickup entity is still live.
func (s *Sandbox) pickupPresent(_ *caller, request *entities.PickupRequest) (message, error) {
	return &entities.AliveResponse{Alive: s.entities.entity(request.GetPickup()) != nil}, nil
}

// moveEntity places any live entity, updating position and facing when given.
func (s *Sandbox) moveEntity(_ *caller, request *entities.MoveEntityRequest) error {
	if err := checkPlacement(request.GetPosition(), request.GetFacing()); err != nil {
		return err
	}
	entity, err := s.entities.live(request.GetEntity())
	if err != nil {
		return err
	}
	entity.move(request.Position, request.Facing)
	return nil
}

// moveNpc places a live unit and reports whether it was still there.
func (s *Sandbox) moveNpc(_ *caller, request *npcs.MoveNpcRequest) (message, error) {
	if err := checkPlacement(request.GetPosition(), request.GetFacing()); err != nil {
		return nil, err
	}
	entity := s.entities.entity(request.GetNpc())
	if entity == nil {
		return &entities.AliveResponse{Alive: false}, nil
	}
	entity.move(request.Position, request.Facing)
	return &entities.AliveResponse{Alive: true}, nil
}

// limitEntity verifies that handle belongs to the calling mod and that all
// player slots are in range.
func (s *Sandbox) limitEntity(from *caller, handle uint32, players []int32) error {
	if s.worldOf(from).placed[handle] == placedNone {
		return errors.New("the mod did not create the entity")
	}
	for _, slot := range players {
		if slot < 0 || slot >= 64 {
			return errors.New("player slot out of range")
		}
	}
	return nil
}

// removePlaced takes any entity the calling mod placed out of the index.
func (s *Sandbox) removePlaced(from *caller, handle uint32) (message, error) {
	placed := s.worldOf(from).placed
	if placed[handle] == placedNone {
		return nil, errors.New("the mod did not create the entity")
	}
	delete(placed, handle)
	return &entities.AliveResponse{Alive: s.entities.drop(handle) != nil}, nil
}

// removeEntity takes an entity the calling mod made out of the index.
func (s *Sandbox) removeEntity(from *caller, request *entities.EntityRequest) (message, error) {
	return s.removePlaced(from, request.GetEntity())
}

// fireInput delivers an input to a live entity. Kill and KillHierarchy take
// it out of the index; any other accepted input leaves it in place. A gone
// entity answers not alive, as the host's world does.
func (s *Sandbox) fireInput(_ *caller, request *entities.FireInputRequest) (message, error) {
	// Refuse an input that runs a script, and any to a refused class.
	if err := rules.RefuseInput(request.GetInput()); err != nil {
		return nil, err
	}
	entity := s.entities.entity(request.GetEntity())
	if entity == nil {
		return &entities.AliveResponse{}, nil
	}
	if err := rules.RefuseEntityClass(entity.class); err != nil {
		return nil, err
	}

	// Remove an entity the input kills.
	switch strings.ToLower(request.GetInput()) {
	case "kill", "killhierarchy":
		s.entities.drop(request.GetEntity())
	}
	return &entities.AliveResponse{Alive: true}, nil
}

// writable returns the live entity handle names when a mod may write field
// on it. It refuses a script field before looking the entity up, as the host
// does.
func (s *Sandbox) writable(handle uint32, field string) (*mapEntity, error) {
	if err := rules.RefuseField(field); err != nil {
		return nil, err
	}
	return s.entities.live(handle)
}

// writeField stores one schema field on a live entity. A targetname write
// re-indexes it, and a placement write moves it.
func (s *Sandbox) writeField(from *caller, request *fields.WriteFieldRequest) error {
	// Check the field and its value, and refuse a class no mod may use.
	entity, err := s.writable(request.GetEntity(), request.GetField())
	if err != nil {
		return err
	}
	raw, err := prepareField(request.GetType(), request.GetValue(), contentAddon(from.build))
	if err != nil {
		return err
	}
	leaf := leafName(request.GetField())
	if text, ok := raw.(string); ok && isOneOf(leaf, "classname") {
		if err := rules.RefuseEntityClass(text); err != nil {
			return err
		}
	}

	// Store it, then move the name and class indexes when those changed. A
	// scalar replaces a list stored under the same field.
	name, class := entity.name, entity.class
	entity.apply(leaf, raw)
	s.entities.byName.move(request.GetEntity(), name, entity.name)
	s.entities.byClass.move(request.GetEntity(), class, entity.class)
	delete(entity.lists, leaf)
	return nil
}

// writeFieldList replaces one list field, such as m_TargetEntities, so
// ReadFieldList returns the same elements.
func (s *Sandbox) writeFieldList(from *caller, request *fields.WriteFieldListRequest) error {
	// Refuse a field a mod may not write.
	entity, err := s.writable(request.GetEntity(), request.GetField())
	if err != nil {
		return err
	}
	if request.GetType() == fields.FieldType_FIELD_TYPE_UNKNOWN {
		return errUnknownType
	}

	// Check every element before replacing the list, so a bad element leaves
	// the previous one in place.
	list, addon := &fieldList{kind: request.GetType()}, contentAddon(from.build)
	for _, value := range request.GetValues() {
		raw, err := prepareField(request.GetType(), value, addon)
		if err != nil {
			return err
		}
		if text, ok := raw.(string); ok && request.GetType() == fields.FieldType_FIELD_TYPE_STRING {
			value = &fields.FieldValue{Value: &fields.FieldValue_Text{Text: text}}
		}
		list.values = append(list.values, value)
	}
	if entity.lists == nil {
		entity.lists = map[string]*fieldList{}
	}
	entity.lists[leafName(request.GetField())] = list
	return nil
}

// prepareField checks that value fits kind and expands {addon} in a string,
// or gives the reason it does not fit.
func prepareField(kind fields.FieldType, value *fields.FieldValue, addon string) (any, error) {
	// Fit the value, then expand its text.
	if kind == fields.FieldType_FIELD_TYPE_UNKNOWN {
		return nil, errUnknownType
	}
	raw := rawOfField(value)
	if raw == nil || fieldValue(raw, kind) == nil {
		return nil, errFieldType
	}
	if text, ok := raw.(string); ok && kind == fields.FieldType_FIELD_TYPE_STRING {
		return withAddon(text, addon), nil
	}
	return raw, nil
}

// apply stores raw under field, and under the keyvalue that field reads as.
// A targetname or classname changes the entity's identity; an origin or
// angles changes its placement.
func (entity *mapEntity) apply(field string, raw any) {
	// Name the entity as the game does.
	leaf := leafName(field)
	if text, ok := raw.(string); ok {
		switch {
		case isOneOf(leaf, "targetname"):
			entity.name = presentName(text)
			raw = entity.name
		case text != "" && isOneOf(leaf, "classname"):
			entity.class = text
		}
	}

	// Store it under both names.
	entity.keys[leaf] = raw
	if mapped := schemaKeyValues[leaf]; mapped != "" && !strings.EqualFold(mapped, leaf) {
		entity.keys[mapped] = raw
	}

	// Move an entity whose place it is.
	switch {
	case isOneOf(leaf, "origin", "m_vecAbsOrigin", "m_vecOrigin"):
		if position, ok := vec3Of(raw); ok {
			entity.position = position
			entity.keys["origin"] = rawOfVector(position)
		}
	case isOneOf(leaf, "angles", "m_angAbsRotation", "m_angRotation"):
		if facing, ok := anglesOf(raw); ok {
			entity.facing = facing
			entity.keys["angles"] = rawOfAngles(facing)
		}
	}
}

// placeKeys records the entity's placement as origin and angles keyvalues,
// so ReadField sees the same place as EntityPosition.
func (entity *mapEntity) placeKeys() {
	entity.keys["origin"] = rawOfVector(entity.position)
	entity.keys["angles"] = rawOfAngles(entity.facing)
}

// isOneOf reports whether field, or the keyvalue it reads as, is one of
// names, without case.
func isOneOf(field string, names ...string) bool {
	mapped := schemaKeyValues[field]
	return slices.ContainsFunc(names, func(name string) bool {
		return strings.EqualFold(field, name) || strings.EqualFold(mapped, name)
	})
}

// contentAddon is the mod's content addon, which {addon} expands to: the
// manifest's own name, or slug-version when it names none.
func contentAddon(build *Build) string {
	if addon := build.Manifest.GetContentAddon(); addon != "" {
		return addon
	}
	return build.Manifest.GetSlug() + "-" + build.Manifest.GetVersion()
}

// withAddon returns text with each {addon} replaced by addon.
func withAddon(text, addon string) string {
	return strings.ReplaceAll(text, "{addon}", addon)
}

// checkPlacement refuses a place the host would not put an entity at; an
// omitted one places at zero. The host places entities in float32, so a
// number past float32's range is nonfinite there too.
func checkPlacement(position *geometry.Vec3, facing *geometry.EulerAngles) error {
	for _, v := range []float64{
		position.GetX(), position.GetY(), position.GetZ(),
		facing.GetPitch(), facing.GetYaw(), facing.GetRoll(),
	} {
		if placed := float64(float32(v)); math.IsNaN(placed) || math.IsInf(placed, 0) {
			return errors.New("entity placement is nonfinite")
		}
	}
	return nil
}

// rawOfField reads a schema field value as a keyvalue fieldValue can read
// back, or nil when it holds nothing.
func rawOfField(value *fields.FieldValue) any {
	switch v := value.GetValue().(type) {
	case *fields.FieldValue_Boolean:
		return v.Boolean
	case *fields.FieldValue_Number:
		return v.Number
	case *fields.FieldValue_Integer:
		return v.Integer
	case *fields.FieldValue_Text:
		return v.Text
	case *fields.FieldValue_Vector:
		return rawOfVector(v.Vector)
	default:
		return nil
	}
}

// rawOfEntity reads a spawn key value the same way.
func rawOfEntity(value *entities.EntityValue) any {
	switch v := value.GetValue().(type) {
	case *entities.EntityValue_Boolean:
		return v.Boolean
	case *entities.EntityValue_Integer:
		return int64(v.Integer)
	case *entities.EntityValue_Number:
		return float64(v.Number)
	case *entities.EntityValue_Text:
		return v.Text
	case *entities.EntityValue_Vector:
		return rawOfVector(v.Vector)
	case *entities.EntityValue_Color:
		return int64(v.Color)
	default:
		return nil
	}
}

// rawOfVector reads a vector as a lump stores one, or nil for none.
func rawOfVector(vector *geometry.Vec3) any {
	if vector == nil {
		return nil
	}
	return []any{vector.GetX(), vector.GetY(), vector.GetZ()}
}

// rawOfAngles reads angles as a lump stores them.
func rawOfAngles(angles *geometry.EulerAngles) any {
	return []any{angles.GetPitch(), angles.GetYaw(), angles.GetRoll()}
}
