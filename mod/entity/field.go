// Package entity reads and writes the fields of live entities, sends them
// inputs and creates them, through typed classes generated from the game's
// schema and entity dump by modlock-entitygen.
//
// Each server entity class is a type over CEntityInstance, such as
// CCitadelPlayerPawn. Address an entity by its handle, then get or set a field
// through the method named after it without its m_ prefix:
//
//	pawn, _ := player.Pawn()
//	hero := entity.CCitadelPlayerPawn{Handle: pawn.GetEntity()}
//	level, err := hero.NLevel().Get()
//
// A class has the methods of the fields and inputs it declares. Convert it to
// a base class to reach the base's, which costs nothing:
//
//	base := entity.CBaseEntity(hero)
//	health, err := base.IHealth().Get()
//	err = base.IHealth().Set(health + 100)
//	_, err = base.InputKill()
//
// Each designer name is a Designer named in camel case, whose Create spawns
// the entity with the spawn key values its key value struct sets:
//
//	lane := int32(2)
//	boss, err := entity.NpcTrooperBoss.Create(
//		&mod.EntityOptions{Position: &mod.Vector{Z: 128}},
//		&entity.CNPC_TrooperBossKeys{LaneNum: &lane},
//	)
//
// Each field finds itself by name, so a game update that moves the field
// needs no new build of the mod. The host refuses a handle whose entity is
// not of the class, so a mismatched class fails instead of touching another
// entity's memory. mod.EntityClass names the class a handle holds.
package entity

import "github.com/paralin/modlock/mod"

// Field names one schema field of one entity: the class that declares it
// and its name. The type wrapping it says how the host reads it.
type Field struct {
	// Handle names the entity.
	Handle uint32
	// ClassName is the class that declares the field.
	ClassName string
	// Name is the field's schema name, such as m_iHealth.
	Name string
}

// read reads the field as typ and returns the value the host sends for it.
func read[T bool | string | float64 | int64 | *mod.Vector](f Field, typ mod.FieldType) (T, error) {
	value, err := mod.ReadField(f.Handle, f.ClassName, f.Name, typ)
	return as[T](value), err
}

// write writes the field as typ.
func (f Field) write(typ mod.FieldType, value any) error {
	return mod.WriteField(f.Handle, f.ClassName, f.Name, typ, value)
}

// Numeric lists the Go types of numeric fields.
type Numeric interface {
	int8 | int16 | int32 | uint8 | uint16 | uint32 | int64 | uint64 | float32 | float64
}

// Number is a numeric field.
type Number[T Numeric] struct{ Field }

// Get reads the field.
func (f Number[T]) Get() (T, error) {
	value, err := mod.ReadField(f.Handle, f.ClassName, f.Name, numberType[T]())
	return toNumber[T](value), err
}

// Set writes the field.
func (f Number[T]) Set(value T) error {
	return f.write(numberType[T](), fromNumber(value))
}

// toNumber returns the number the host sent, or zero for no value.
func toNumber[T Numeric](value any) T {
	switch value := value.(type) {
	case int64:
		return T(value)
	case float64:
		return T(value)
	}
	return 0
}

// fromNumber returns value as the host takes it: a 64-bit integer as an
// int64, since a float64 holds one inexactly, and any other number as a
// float64.
func fromNumber[T Numeric](value T) any {
	switch value := any(value).(type) {
	case int64:
		return value
	case uint64:
		return int64(value)
	}
	return float64(value)
}

// numberType returns the field type the host reads T as.
func numberType[T Numeric]() mod.FieldType {
	switch any(T(0)).(type) {
	case int8:
		return mod.FieldTypeInt8
	case int16:
		return mod.FieldTypeInt16
	case int32:
		return mod.FieldTypeInt32
	case uint8:
		return mod.FieldTypeUint8
	case uint16:
		return mod.FieldTypeUint16
	case uint32:
		return mod.FieldTypeUint32
	case int64:
		return mod.FieldTypeInt64
	case uint64:
		return mod.FieldTypeUint64
	case float32:
		return mod.FieldTypeFloat32
	default:
		return mod.FieldTypeFloat64
	}
}

// Bool is a boolean field.
type Bool struct{ Field }

// Get reads the field.
func (f Bool) Get() (bool, error) { return read[bool](f.Field, mod.FieldTypeBool) }

// Set writes the field.
func (f Bool) Set(value bool) error { return f.write(mod.FieldTypeBool, value) }

// Text is a string field, which the host can read but not write.
type Text struct{ Field }

// Get reads the field.
func (f Text) Get() (string, error) { return read[string](f.Field, mod.FieldTypeString) }

// Vector is a position or direction field.
type Vector struct{ Field }

// Get reads the field.
func (f Vector) Get() (*mod.Vector, error) {
	return read[*mod.Vector](f.Field, mod.FieldTypeVector)
}

// Set writes the field.
func (f Vector) Set(value *mod.Vector) error { return f.write(mod.FieldTypeVector, value) }

// Angles is a rotation field, which the host reads as a vector of pitch, yaw
// and roll.
type Angles struct{ Field }

// Get reads the field.
func (f Angles) Get() (*mod.Angles, error) {
	value, err := read[*mod.Vector](f.Field, mod.FieldTypeVector)
	return &mod.Angles{Pitch: value.GetX(), Yaw: value.GetY(), Roll: value.GetZ()}, err
}

// Set writes the field.
func (f Angles) Set(value *mod.Angles) error {
	return f.write(mod.FieldTypeVector, &mod.Vector{X: value.GetPitch(), Y: value.GetYaw(), Z: value.GetRoll()})
}

// readList reads the field as a list of typ, each element through convert.
func readList[T any](f Field, typ mod.FieldType, convert func(any) T) ([]T, error) {
	// Keep an element per value, so a list of an unread type is all zeros.
	values, err := mod.ReadFieldList(f.Handle, f.ClassName, f.Name, typ)
	list := make([]T, len(values))
	for i, value := range values {
		list[i] = convert(value)
	}
	return list, err
}

// writeList replaces the field's elements, each written as typ through
// convert.
func writeList[T any](f Field, typ mod.FieldType, values []T, convert func(T) any) error {
	elements := make([]any, len(values))
	for i, value := range values {
		elements[i] = convert(value)
	}
	return mod.WriteFieldList(f.Handle, f.ClassName, f.Name, typ, elements)
}

// as returns value as a T, or T's zero value for another type.
func as[T any](value any) T {
	typed, _ := value.(T)
	return typed
}

// boxed returns value unchanged, for writeList.
func boxed[T any](value T) any { return value }

// List is a field that holds a list of numbers, or of handles as the numbers
// the host reads them as. A list field is a CUtlVector of the game, such as
// the banned heroes of CCitadelGameRules.
type List[T Numeric] struct{ Field }

// Get reads the elements.
func (f List[T]) Get() ([]T, error) {
	return readList(f.Field, numberType[T](), toNumber[T])
}

// Set replaces the elements, growing the list when it holds fewer.
func (f List[T]) Set(values []T) error {
	return writeList(f.Field, numberType[T](), values, fromNumber[T])
}

// BoolList is a field that holds a list of booleans.
type BoolList struct{ Field }

// Get reads the elements.
func (f BoolList) Get() ([]bool, error) { return readList(f.Field, mod.FieldTypeBool, as[bool]) }

// Set replaces the elements, growing the list when it holds fewer.
func (f BoolList) Set(values []bool) error {
	return writeList(f.Field, mod.FieldTypeBool, values, boxed[bool])
}

// VectorList is a field that holds a list of positions or directions.
type VectorList struct{ Field }

// Get reads the elements.
func (f VectorList) Get() ([]*mod.Vector, error) {
	return readList(f.Field, mod.FieldTypeVector, as[*mod.Vector])
}

// Set replaces the elements, growing the list when it holds fewer.
func (f VectorList) Set(values []*mod.Vector) error {
	return writeList(f.Field, mod.FieldTypeVector, values, boxed[*mod.Vector])
}

// TextList is a field that holds a list of strings, which the host can read
// but not write.
type TextList struct{ Field }

// Get reads the elements.
func (f TextList) Get() ([]string, error) {
	return readList(f.Field, mod.FieldTypeString, as[string])
}

// Class is an entity class: CEntityInstance or a class defined over it.
type Class interface {
	~struct{ Handle uint32 }
}

// noEntity is the handle of a field that names no entity.
const noEntity = 0xffffffff

// Handle is a field that names another entity, of class T.
type Handle[T Class] struct{ Field }

// Get reads the field and addresses the entity it names. A field that names
// none answers the handle 0xffffffff, which no entity has.
func (f Handle[T]) Get() (T, error) {
	value, err := mod.ReadField(f.Handle, f.ClassName, f.Name, mod.FieldTypeHandle)
	return named[T](value), err
}

// named addresses the entity whose handle value holds, or no entity when it
// holds none.
func named[T Class](value any) T {
	handle, ok := value.(float64)
	if !ok {
		handle = noEntity
	}
	return T(CEntityInstance{Handle: uint32(handle)})
}

// Set points the field at value.
func (f Handle[T]) Set(value T) error {
	return f.write(mod.FieldTypeHandle, float64(CEntityInstance(value).Handle))
}
