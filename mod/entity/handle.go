package entity

import "github.com/paralin/modlock/mod"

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
