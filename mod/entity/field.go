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
	typed, _ := value.(T)
	return typed, err
}

// write writes the field as typ.
func (f Field) write(typ mod.FieldType, value any) error {
	return mod.WriteField(f.Handle, f.ClassName, f.Name, typ, value)
}
