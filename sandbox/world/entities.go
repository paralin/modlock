package world

import (
	"strings"

	"github.com/paralin/modlock/sandbox/hostcall"
	"github.com/paralin/modlock/src/geometry"
	"github.com/paralin/modlock/src/wasm/entities"
	"github.com/paralin/modlock/src/wasm/fields"
	"github.com/paralin/modlock/src/wasm/npcs"
	"github.com/pkg/errors"
)

// hostPlayerSlots is how many player slots a server addresses, past those the
// sandbox seats.
const hostPlayerSlots = 64

// The most one call takes, as the host bounds it.
const (
	// maxValues bounds the values one ReadFields call reads.
	maxValues = 10000
	// maxEntities bounds the entities one EntityPositions or MoveEntities call
	// takes.
	maxEntities = 5000
)

// The host words a call on an entity it refuses this way.
var (
	// errNotLive refuses a handle with no entity.
	errNotLive = errors.New("no live entity has that handle")
	// errNotCreated refuses an entity another mod or the map made.
	errNotCreated = errors.New("the mod did not create the entity")
)

// placedKind is which call placed an entity a mod made.
type placedKind int

const (
	// placedEntity is an entity from CreateEntity, SpawnNpc or CreatePickup.
	placedEntity placedKind = iota
	// placedText is a text object.
	placedText
	// placedEffect is a model, a particle or a fog box.
	placedEffect
)

// modWorld is one mod's part of the world. It answers the mod's calls: any mod
// finds, moves and writes every entity, but hides and removes only its own.
type modWorld struct {
	// index finds every entity in the world.
	index *index
	// addon is what {addon} expands to in the mod's paths.
	addon string
	// placed holds how the mod made each entity, by the handle its create call
	// returned. Kill leaves a handle here, so a later RemoveEntity reports the
	// entity already gone instead of refusing it.
	placed map[uint32]placedKind
	// warn writes a line to the mod's log.
	warn func(text string)
	// warned holds the lines warn wrote, since each is written once.
	warned map[string]struct{}
}

// place indexes an entity the mod made and returns its handle.
func (m *modWorld) place(kind placedKind, made *entity) uint32 {
	made.placeKeys()
	handle := m.index.add(made)
	m.placed[handle] = kind
	return handle
}

// expand replaces each {addon} in text with the mod's content addon.
func (m *modWorld) expand(text string) string {
	return strings.ReplaceAll(text, "{addon}", m.addon)
}

// findEntities answers with the live entities of a designer class.
func (m *modWorld) findEntities(request *entities.FindEntitiesRequest) (hostcall.Message, error) {
	return &entities.EntitiesResponse{Entities: m.index.ofClass(request.GetClassName())}, nil
}

// findEntitiesByName answers with the live entities of a targetname.
func (m *modWorld) findEntitiesByName(request *entities.FindEntitiesByNameRequest) (hostcall.Message, error) {
	return &entities.EntitiesResponse{Entities: m.index.named(request.GetName())}, nil
}

// entityPosition answers with where an entity stands and faces.
func (m *modWorld) entityPosition(request *entities.EntityRequest) (hostcall.Message, error) {
	found := m.index.entity(request.GetEntity())
	if found == nil {
		return nil, errNotLive
	}
	return &entities.EntityPositionResponse{Placement: &entities.EntityPlacement{
		Position: hostcall.Vec3(found.position),
		Facing:   hostcall.Angles(found.facing),
	}}, nil
}

// entityPositions answers with where many entities stand, leaving out those
// that are gone. The sandbox moves nothing by itself, so each velocity is zero.
func (m *modWorld) entityPositions(request *entities.EntityPositionsRequest) (hostcall.Message, error) {
	if asked := len(request.GetEntities()); asked > maxEntities {
		return nil, errors.Errorf("a call places at most %d entities, and this one asks for %d", maxEntities, asked)
	}
	placements := &entities.EntityPlacements{}
	for _, handle := range request.GetEntities() {
		found := m.index.entity(handle)
		if found == nil {
			continue
		}
		at, facing := hostcall.Vec3(found.position), hostcall.Angles(found.facing)
		placements.Entities = append(placements.Entities, handle)
		placements.Values = append(placements.Values,
			float32(at.GetX()), float32(at.GetY()), float32(at.GetZ()),
			float32(facing.GetPitch()), float32(facing.GetYaw()), float32(facing.GetRoll()),
			0, 0, 0)
	}
	return &entities.EntityPositionsResponse{Placements: placements}, nil
}

// entityName answers with an entity's targetname.
func (m *modWorld) entityName(request *entities.EntityRequest) (hostcall.Message, error) {
	found := m.index.entity(request.GetEntity())
	if found == nil {
		return nil, errNotLive
	}
	return &entities.EntityNameResponse{Name: found.name}, nil
}

// entityClass answers with an entity's designer class.
func (m *modWorld) entityClass(request *entities.EntityRequest) (hostcall.Message, error) {
	found := m.index.entity(request.GetEntity())
	if found == nil {
		return nil, errNotLive
	}
	return &entities.EntityClassResponse{Name: &entities.EntityClassName{DesignerName: found.class}}, nil
}

// readField answers with one schema field.
func (m *modWorld) readField(request *fields.ReadFieldRequest) (hostcall.Message, error) {
	// Find the entity.
	found := m.index.entity(request.GetEntity())
	if found == nil {
		return nil, errNotLive
	}

	// Read the field as the type the request names.
	value, err := found.read(request)
	if err != nil {
		return nil, err
	}
	return &fields.FieldResponse{Value: value}, nil
}

// readFields answers with several schema fields of many entities, naming the
// entities that are gone and those that refuse a field.
func (m *modWorld) readFields(request *fields.ReadFieldsRequest) (hostcall.Message, error) {
	// Refuse a call the host would refuse.
	if values := max(len(request.GetEntities()), 1) * max(len(request.GetFields()), 1); values > maxValues {
		return nil, errors.Errorf("a call reads at most %d values, and this one asks for %d", maxValues, values)
	}

	// Give each field a column.
	read := &fields.FieldColumns{}
	for _, name := range request.GetFields() {
		if name.GetType() == fields.FieldType_FIELD_TYPE_UNKNOWN {
			return nil, errUnknownType
		}
		read.Columns = append(read.Columns, &fields.FieldColumn{})
	}

	for _, handle := range request.GetEntities() {
		// Note an entity that is gone.
		found := m.index.entity(handle)
		if found == nil {
			read.Gone = append(read.Gone, handle)
			continue
		}
		read.Entities = append(read.Entities, handle)

		// Read each field into its column, where a refused one keeps its place.
		for at, name := range request.GetFields() {
			column := read.Columns[at]
			value, err := found.read(&fields.ReadFieldRequest{
				Entity: handle, ClassName: name.GetClassName(), Field: name.GetField(), Type: name.GetType(),
			})
			if err != nil {
				if len(column.Refused) == 0 {
					column.Error = err.Error()
				}
				column.Refused = append(column.Refused, handle)
			}
			addValue(column, name.GetType(), value)
		}
	}
	return &fields.ReadFieldsResponse{Read: read}, nil
}

// addValue appends value, a field read as kind, to the list of column that
// holds the kind. A nil value appends zeros or an empty text.
func addValue(column *fields.FieldColumn, kind fields.FieldType, value *fields.FieldValue) {
	switch kind {
	case fields.FieldType_FIELD_TYPE_STRING:
		column.Texts = append(column.Texts, value.GetText())
	case fields.FieldType_FIELD_TYPE_INT64, fields.FieldType_FIELD_TYPE_UINT64:
		column.Integers = append(column.Integers, value.GetInteger())
	case fields.FieldType_FIELD_TYPE_VECTOR:
		vector := value.GetVector()
		column.Numbers = append(column.Numbers, vector.GetX(), vector.GetY(), vector.GetZ())
	case fields.FieldType_FIELD_TYPE_BOOL:
		number := 0.0
		if value.GetBoolean() {
			number = 1
		}
		column.Numbers = append(column.Numbers, number)
	default:
		column.Numbers = append(column.Numbers, value.GetNumber())
	}
}

// readFieldList answers with the elements of one list field.
func (m *modWorld) readFieldList(request *fields.ReadFieldRequest) (hostcall.Message, error) {
	// Find the entity.
	found := m.index.entity(request.GetEntity())
	if found == nil {
		return nil, errNotLive
	}

	// Read its elements as the type the request names.
	values, err := found.readList(request)
	if err != nil {
		return nil, err
	}
	return &fields.FieldListResponse{Values: values}, nil
}

// writeField stores one schema field.
func (m *modWorld) writeField(request *fields.WriteFieldRequest) (hostcall.Message, error) {
	// Refuse a script field before looking the entity up, as the host does.
	if err := checkField(request.GetField()); err != nil {
		return nil, err
	}
	if m.index.entity(request.GetEntity()) == nil {
		return nil, errNotLive
	}
	raw, err := m.checkValue(request.GetType(), request.GetValue())
	if err != nil {
		return nil, err
	}

	// Refuse to rename its class onto one a mod may not create.
	leaf := leafName(request.GetField())
	if class, ok := raw.(string); ok && isOneOf(leaf, schemaKeyValues[leaf], "classname") {
		if err := checkClass(class); err != nil {
			return nil, err
		}
	}
	m.index.write(request.GetEntity(), request.GetField(), raw)
	return nil, nil
}

// writeFieldList replaces one list field, such as m_TargetEntities, so
// ReadFieldList returns the same elements.
func (m *modWorld) writeFieldList(request *fields.WriteFieldListRequest) (hostcall.Message, error) {
	// Find the entity.
	if err := checkField(request.GetField()); err != nil {
		return nil, err
	}
	written := m.index.entity(request.GetEntity())
	if written == nil {
		return nil, errNotLive
	}
	kind := request.GetType()
	if kind == fields.FieldType_FIELD_TYPE_UNKNOWN {
		return nil, errUnknownType
	}

	// Check every element before replacing the list, so a bad element leaves
	// the previous one in place.
	values := make([]*fields.FieldValue, 0, len(request.GetValues()))
	for _, value := range request.GetValues() {
		raw, err := m.checkValue(kind, value)
		if err != nil {
			return nil, err
		}
		if text, ok := raw.(string); ok && kind == fields.FieldType_FIELD_TYPE_STRING {
			value = &fields.FieldValue{Value: &fields.FieldValue_Text{Text: text}}
		}
		values = append(values, value)
	}
	written.setList(request.GetField(), kind, values)
	return nil, nil
}

// checkValue returns value as a keyvalue, with {addon} expanded in a string,
// or refuses one that does not fit kind.
func (m *modWorld) checkValue(kind fields.FieldType, value *fields.FieldValue) (any, error) {
	// Refuse a value that does not fit.
	if kind == fields.FieldType_FIELD_TYPE_UNKNOWN {
		return nil, errUnknownType
	}
	raw := rawOfField(value)
	if raw == nil || fieldValue(raw, kind) == nil {
		return nil, errMisfit
	}

	// Expand a string, which may name the mod's content.
	if text, ok := raw.(string); ok && kind == fields.FieldType_FIELD_TYPE_STRING {
		return m.expand(text), nil
	}
	return raw, nil
}

// createEntity answers with the handle of a new entity.
func (m *modWorld) createEntity(request *entities.EntityOptions) (hostcall.Message, error) {
	handle, err := m.create(request)
	if err != nil {
		return nil, err
	}
	return &entities.EntityResponse{Entity: handle}, nil
}

// spawnNpc places a unit. The sandbox does not run units, so ReadNpc finds
// none of them.
func (m *modWorld) spawnNpc(request *npcs.NpcOptions) (hostcall.Message, error) {
	handle, err := m.create(&entities.EntityOptions{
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
	return &npcs.NpcResponse{Npc: handle}, nil
}

// createPickup places a pickup, which no one collects here.
func (m *modWorld) createPickup(request *entities.CreatePickupRequest) (hostcall.Message, error) {
	// Name the class of its kind.
	class := "citadel_item_pickup"
	if request.GetKind() == entities.PickupKind_PICKUP_KIND_URN {
		class = "citadel_item_pickup_idol"
	}

	// Place it.
	handle, err := m.create(&entities.EntityOptions{DesignerName: class, Position: request.GetPosition()})
	if err != nil {
		return nil, err
	}
	return &entities.PickupResponse{Pickup: handle}, nil
}

// create places an entity with the placement, key values and fields options
// give, or refuses a spawn the host would, which leaves nothing behind.
func (m *modWorld) create(options *entities.EntityOptions) (uint32, error) {
	// Refuse a class that runs console lines, then apply the key values.
	designer := options.GetDesignerName()
	if err := checkClass(designer); err != nil {
		return 0, err
	}
	created := &entity{
		class:    designer,
		position: hostcall.Vec3(options.GetPosition()),
		facing:   hostcall.Angles(options.GetFacing()),
		keys:     map[string]any{"classname": designer, "teamnumber": float64(options.GetTeam())},
	}
	for _, pair := range options.GetKeyValues() {
		if err := checkKeyValue(pair.GetKey()); err != nil {
			return 0, err
		}
		raw := rawOfEntity(pair.GetValue())
		if raw == nil {
			return 0, errors.New("key value " + pair.GetKey() + " has no value")
		}
		if text, ok := raw.(string); ok {
			raw = m.expand(text)
		}
		created.set(pair.GetKey(), raw)
	}

	// Refuse a spawn the game would reject.
	if designer == "" {
		return 0, errors.New("an entity needs a designer name")
	}
	if !finitePlacement(options.GetPosition(), options.GetFacing()) {
		return 0, errNonfinite
	}

	// Write the fields the host writes before spawn.
	for _, write := range options.GetFields() {
		if err := checkField(write.GetField()); err != nil {
			return 0, err
		}
		raw, err := m.checkValue(write.GetType(), write.GetValue())
		if err != nil {
			return 0, err
		}
		created.set(write.GetField(), raw)
	}

	// A key or field can rename the class onto one the host refuses.
	if err := checkClass(created.class); err != nil {
		return 0, err
	}
	return m.place(placedEntity, created), nil
}

// moveEntity places an entity, and leaves a player's pawn, whose handle is not
// one of the world's, where it stands.
func (m *modWorld) moveEntity(request *entities.MoveEntityRequest) (hostcall.Message, error) {
	if moved := m.index.entity(request.GetEntity()); moved != nil {
		moved.move(m.finiteParts("MoveEntity", request.GetPosition(), request.GetFacing(), request.GetVelocity()))
	} else if request.GetEntity() >= FirstEntity {
		return nil, errNotLive
	}
	return nil, nil
}

// moveEntities places many entities from lists of three numbers for each, and
// names those that did not move.
func (m *modWorld) moveEntities(request *entities.MoveEntitiesRequest) (hostcall.Message, error) {
	handles := request.GetEntities()
	positions, facings, velocities := request.GetPositions(), request.GetFacings(), request.GetVelocities()
	if len(handles) > maxEntities {
		return nil, errors.Errorf("a call moves at most %d entities, and this one asks for %d", maxEntities, len(handles))
	}
	for _, list := range [][]float32{positions, facings, velocities} {
		if len(list) != 0 && len(list) != 3*len(handles) {
			return nil, errors.New("each list needs three numbers for each entity")
		}
	}

	// Move each entity as moveEntity does, but refuse a number that is not finite.
	result := &entities.MoveEntitiesResult{}
	for at, handle := range handles {
		move := &entities.MoveEntityRequest{Entity: handle}
		if len(positions) != 0 {
			at := positions[3*at:]
			move.Position = &geometry.Vec3{X: float64(at[0]), Y: float64(at[1]), Z: float64(at[2])}
		}
		if len(facings) != 0 {
			at := facings[3*at:]
			move.Facing = &geometry.EulerAngles{Pitch: float64(at[0]), Yaw: float64(at[1]), Roll: float64(at[2])}
		}
		if len(velocities) != 0 {
			at := velocities[3*at:]
			move.Velocity = &geometry.Vec3{X: float64(at[0]), Y: float64(at[1]), Z: float64(at[2])}
		}
		err := errNonfiniteMove
		if finitePlacement(move.Position, move.Facing) && finitePlacement(move.Velocity, nil) {
			_, err = m.moveEntity(move)
		}
		if err != nil {
			if len(result.Unmoved) == 0 {
				result.Error = err.Error()
			}
			result.Unmoved = append(result.Unmoved, handle)
		}
	}
	return &entities.MoveEntitiesResponse{Result: result}, nil
}

// moveNpc places a unit and answers whether it is alive.
func (m *modWorld) moveNpc(request *npcs.MoveNpcRequest) (hostcall.Message, error) {
	moved := m.index.entity(request.GetNpc())
	if moved != nil {
		moved.move(m.finiteParts("MoveNpc", request.GetPosition(), request.GetFacing(), request.GetVelocity()))
	}
	return alive(moved != nil), nil
}

// pickupPresent answers whether a pickup is still there.
func (m *modWorld) pickupPresent(request *entities.PickupRequest) (hostcall.Message, error) {
	return alive(m.index.entity(request.GetPickup()) != nil), nil
}

// setEntityHidden hides an entity from every player or shows it to them.
func (m *modWorld) setEntityHidden(request *entities.SetEntityHiddenRequest) (hostcall.Message, error) {
	return m.limit(request.GetEntity(), nil)
}

// showEntityOnlyTo hides an entity from every player but the ones named.
func (m *modWorld) showEntityOnlyTo(request *entities.ShowEntityOnlyToRequest) (hostcall.Message, error) {
	return m.limit(request.GetEntity(), request.GetPlayers())
}

// showEntityToAll shows an entity to every player.
func (m *modWorld) showEntityToAll(request *entities.EntityRequest) (hostcall.Message, error) {
	return m.limit(request.GetEntity(), nil)
}

// limit answers a call that hides an entity from players or shows it to them.
// The one player here plays no client that would draw it, so the call only
// checks that the mod made the entity and that every slot is a player's.
func (m *modWorld) limit(handle uint32, players []int32) (hostcall.Message, error) {
	if _, ok := m.placed[handle]; !ok {
		return nil, errNotCreated
	}
	for _, slot := range players {
		if slot < 0 || slot >= hostPlayerSlots {
			return nil, errors.New("player slot out of range")
		}
	}
	return nil, nil
}

// remove takes out an entity the mod made and answers whether it was live. Any
// other entity, including one the mod already removed, is refused.
func (m *modWorld) remove(handle uint32) (hostcall.Message, error) {
	if _, ok := m.placed[handle]; !ok {
		return nil, errNotCreated
	}
	delete(m.placed, handle)
	return alive(m.index.remove(handle) != nil), nil
}

// fireInput sends an input to an entity. Kill and KillHierarchy, in any case,
// remove it; any other input the host accepts leaves it in place. An entity
// already gone answers not alive.
func (m *modWorld) fireInput(request *entities.FireInputRequest) (hostcall.Message, error) {
	// Refuse what the host refuses to send.
	if err := checkInput(request.GetInput()); err != nil {
		return nil, err
	}
	target := m.index.entity(request.GetEntity())
	if target == nil {
		return alive(false), nil
	}
	if err := checkClass(target.class); err != nil {
		return nil, err
	}

	// Send it.
	switch strings.ToLower(request.GetInput()) {
	case "kill", "killhierarchy":
		m.index.remove(request.GetEntity())
	}
	return alive(true), nil
}

// alive answers whether the entity a call acted on was there.
func alive(there bool) hostcall.Message {
	return &entities.AliveResponse{Alive: there}
}
