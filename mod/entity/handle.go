package entity

import "github.com/paralin/modlock/mod"

// Class is an entity class: CEntityInstance or a class defined over it.
type Class interface {
	~struct{ Handle uint32 }
}

// Handle is a field that names another entity, of class T.
type Handle[T Class] struct{ Field }

// Get reads the field and addresses the entity it names.
func (f Handle[T]) Get() (T, error) {
	value, err := read[float64](f.Field, mod.FieldTypeHandle)
	return T(CEntityInstance{Handle: uint32(value)}), err
}

// Set points the field at value.
func (f Handle[T]) Set(value T) error {
	return f.write(mod.FieldTypeHandle, float64(CEntityInstance(value).Handle))
}
