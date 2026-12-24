package world

import (
	"strings"

	"github.com/paralin/modlock/src/geometry"
	"github.com/paralin/modlock/src/wasm/fields"
	"github.com/pkg/errors"
)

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

// prefabPrefix is the marker Hammer puts before the targetname of an entity
// placed from a prefab, such as [PR#]sapphire_trooper_detector. Compiled lumps
// keep it, but the game drops it at spawn: FindEntitiesByName finds the bare
// name and nothing by the prefixed one.
const prefabPrefix = "[PR#]"

// The host words a field it cannot read or write this way.
var (
	errUnknownType = errors.New("the field type is unknown")
	errMisfit      = errors.New("the value does not fit the field type")
)

// entity is one entity of the map, or one a mod created.
type entity struct {
	// name is the entity's targetname, as the game matches it.
	name string
	// class is its designer class.
	class string
	// position and facing place it, at the origin facing ahead when nil.
	position *geometry.Vec3
	facing   *geometry.EulerAngles
	// keys are its keyvalues: decoded KeyValues3 from a lump, text from a
	// fixture, or the values a mod gave.
	keys map[string]any
	// lists holds the list fields WriteFieldList replaced, such as
	// m_TargetEntities, by the field's leaf name.
	lists map[string]*fieldList
}

// fieldList is one list field, stored as ReadFieldList returns it.
type fieldList struct {
	// kind is the type of each element.
	kind fields.FieldType
	// values are the elements.
	values []*fields.FieldValue
}

// newMapEntity returns the entity a lump's keyvalues describe.
func newMapEntity(keys map[string]any) *entity {
	// Present the targetname as the game does, without its prefab prefix.
	name, _ := keys["targetname"].(string)
	if bare, found := strings.CutPrefix(name, prefabPrefix); found {
		name = bare
		keys["targetname"] = bare
	}

	// Read its class and placement.
	class, _ := keys["classname"].(string)
	position, _ := vec3Of(keys["origin"])
	facing, _ := anglesOf(keys["angles"])
	return &entity{name: name, class: class, position: position, facing: facing, keys: keys}
}

// move places the entity and turns it, keeping either one that is nil.
func (e *entity) move(position *geometry.Vec3, facing *geometry.EulerAngles) {
	if position != nil {
		e.position = position.CloneVT()
	}
	if facing != nil {
		e.facing = facing.CloneVT()
	}
	e.placeKeys()
}

// placeKeys stores the entity's placement as its origin and angles keyvalues,
// so ReadField sees the same place as EntityPosition.
func (e *entity) placeKeys() {
	e.keys["origin"] = []any{e.position.GetX(), e.position.GetY(), e.position.GetZ()}
	e.keys["angles"] = []any{e.facing.GetPitch(), e.facing.GetYaw(), e.facing.GetRoll()}
}

// set stores raw under field and under the keyvalue that field reads as, in
// place of a list stored there. A targetname or classname changes what the
// entity is found by, and an origin or angles moves it.
func (e *entity) set(field string, raw any) {
	// Store it under both names.
	leaf := leafName(field)
	key := schemaKeyValues[leaf]
	store := func(value any) {
		e.keys[leaf] = value
		if key != "" {
			e.keys[key] = value
		}
	}
	store(raw)
	delete(e.lists, leaf)

	// Follow a write to the entity's name, class or placement.
	switch {
	case isOneOf(leaf, key, "targetname"):
		if name, ok := raw.(string); ok {
			e.name = strings.TrimPrefix(name, prefabPrefix)
			store(e.name)
		}
	case isOneOf(leaf, key, "classname"):
		if class, ok := raw.(string); ok && class != "" {
			e.class = class
		}
	case isOneOf(leaf, key, "origin", "m_vecAbsOrigin", "m_vecOrigin"):
		if position, ok := vec3Of(raw); ok {
			e.position = position
			e.keys["origin"] = []any{position.X, position.Y, position.Z}
		}
	case isOneOf(leaf, key, "angles", "m_angAbsRotation", "m_angRotation"):
		if facing, ok := anglesOf(raw); ok {
			e.facing = facing
			e.keys["angles"] = []any{facing.Pitch, facing.Yaw, facing.Roll}
		}
	}
}

// setList replaces the list field with values of kind.
func (e *entity) setList(field string, kind fields.FieldType, values []*fields.FieldValue) {
	if e.lists == nil {
		e.lists = map[string]*fieldList{}
	}
	e.lists[leafName(field)] = &fieldList{kind: kind, values: values}
}

// read returns the field the request names, from the keyvalue that stores it.
func (e *entity) read(request *fields.ReadFieldRequest) (*fields.FieldValue, error) {
	// Refuse a list, which one value cannot hold.
	if request.GetType() == fields.FieldType_FIELD_TYPE_UNKNOWN {
		return nil, errUnknownType
	}
	if e.lists[leafName(request.GetField())] != nil {
		return nil, errMisfit
	}

	// Read the keyvalue as the type the mod asked for.
	raw, err := e.keyValue(request)
	if err != nil {
		return nil, err
	}
	if value := fieldValue(raw, request.GetType()); value != nil {
		return value, nil
	}
	return nil, errMisfit
}

// readList returns the list field the request names: one WriteFieldList
// stored, or a keyvalue that is a list.
func (e *entity) readList(request *fields.ReadFieldRequest) ([]*fields.FieldValue, error) {
	// Return a stored list of the same type.
	if request.GetType() == fields.FieldType_FIELD_TYPE_UNKNOWN {
		return nil, errUnknownType
	}
	if list := e.lists[leafName(request.GetField())]; list != nil {
		if list.kind != request.GetType() {
			return nil, errMisfit
		}
		return list.values, nil
	}

	// Read each element of a keyvalue array, as a lump may store one.
	raw, err := e.keyValue(request)
	if err != nil {
		return nil, err
	}
	items, listed := raw.([]any)
	if !listed {
		return nil, errMisfit
	}
	values := make([]*fields.FieldValue, 0, len(items))
	for _, item := range items {
		value := fieldValue(item, request.GetType())
		if value == nil {
			return nil, errMisfit
		}
		values = append(values, value)
	}
	return values, nil
}

// keyValue returns the keyvalue that stores the field the request names,
// matched without case as Hammer matches keys.
func (e *entity) keyValue(request *fields.ReadFieldRequest) (any, error) {
	leaf := leafName(request.GetField())
	for _, name := range []string{leaf, schemaKeyValues[leaf]} {
		if name == "" {
			continue
		}
		if value, ok := e.keys[name]; ok {
			return value, nil
		}
		for key, value := range e.keys {
			if strings.EqualFold(key, name) {
				return value, nil
			}
		}
	}
	return nil, errors.New("the map gives the entity no keyvalue for " + request.GetClassName() + "." + request.GetField())
}

// leafName is the field a dotted schema path names, or the field itself.
func leafName(field string) string {
	return field[strings.LastIndexByte(field, '.')+1:]
}

// isOneOf reports whether field, or the keyvalue key it reads as, is one of
// names, without case.
func isOneOf(field, key string, names ...string) bool {
	for _, name := range names {
		if strings.EqualFold(field, name) || strings.EqualFold(key, name) {
			return true
		}
	}
	return false
}
