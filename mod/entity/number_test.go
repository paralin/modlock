package entity

import (
	"testing"

	"github.com/paralin/modlock/mod"
)

// expectType checks the field type the host reads T as.
func expectType[T Numeric](t *testing.T, want mod.FieldType) {
	t.Helper()
	if typ := numberType[T](); typ != want {
		t.Errorf("%T reads as %v, want %v", T(0), typ, want)
	}
}

// TestNumberType reads each Go type as the schema type of its size, the 64-bit
// integers whole.
func TestNumberType(t *testing.T) {
	expectType[int8](t, mod.FieldTypeInt8)
	expectType[int16](t, mod.FieldTypeInt16)
	expectType[int32](t, mod.FieldTypeInt32)
	expectType[uint8](t, mod.FieldTypeUint8)
	expectType[uint16](t, mod.FieldTypeUint16)
	expectType[uint32](t, mod.FieldTypeUint32)
	expectType[int64](t, mod.FieldTypeInt64)
	expectType[uint64](t, mod.FieldTypeUint64)
	expectType[float32](t, mod.FieldTypeFloat32)
	expectType[float64](t, mod.FieldTypeFloat64)
}
