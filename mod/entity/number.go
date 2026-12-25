package entity

import "github.com/paralin/modlock/mod"

// Numeric lists the Go types of numeric fields.
type Numeric interface {
	int8 | int16 | int32 | uint8 | uint16 | uint32 | int64 | uint64 | float32 | float64
}

// Number is a numeric field.
type Number[T Numeric] struct{ Field }

// Get reads the field.
func (f Number[T]) Get() (T, error) {
	typ, wide := numberType[T]()
	if wide {
		value, err := read[int64](f.Field, typ)
		return T(value), err
	}
	value, err := read[float64](f.Field, typ)
	return T(value), err
}

// Set writes the field.
func (f Number[T]) Set(value T) error {
	typ, wide := numberType[T]()
	if wide {
		return f.write(typ, int64(value))
	}
	return f.write(typ, float64(value))
}

// numberType returns the field type the host reads T as, and whether the
// host sends it as an int64 integer rather than a float64 number, which
// holds a 64-bit integer inexactly.
func numberType[T Numeric]() (typ mod.FieldType, wide bool) {
	switch any(T(0)).(type) {
	case int8:
		return mod.FieldTypeInt8, false
	case int16:
		return mod.FieldTypeInt16, false
	case int32:
		return mod.FieldTypeInt32, false
	case uint8:
		return mod.FieldTypeUint8, false
	case uint16:
		return mod.FieldTypeUint16, false
	case uint32:
		return mod.FieldTypeUint32, false
	case int64:
		return mod.FieldTypeInt64, true
	case uint64:
		return mod.FieldTypeUint64, true
	case float32:
		return mod.FieldTypeFloat32, false
	default:
		return mod.FieldTypeFloat64, false
	}
}
