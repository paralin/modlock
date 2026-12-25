package entity

import (
	"testing"

	"github.com/paralin/modlock/mod"
)

// expectType checks the field type and width the host reads T as.
func expectType[T Numeric](t *testing.T, want mod.FieldType, wantWide bool) {
	t.Helper()
	if typ, wide := numberType[T](); typ != want || wide != wantWide {
		t.Errorf("%T reads as %v, wide %v, want %v, wide %v", T(0), typ, wide, want, wantWide)
	}
}

// TestNumberType reads each Go type as the schema type of its size, the 64-bit
// integers whole.
func TestNumberType(t *testing.T) {
	expectType[int8](t, mod.FieldTypeInt8, false)
	expectType[int16](t, mod.FieldTypeInt16, false)
	expectType[int32](t, mod.FieldTypeInt32, false)
	expectType[uint8](t, mod.FieldTypeUint8, false)
	expectType[uint16](t, mod.FieldTypeUint16, false)
	expectType[uint32](t, mod.FieldTypeUint32, false)
	expectType[int64](t, mod.FieldTypeInt64, true)
	expectType[uint64](t, mod.FieldTypeUint64, true)
	expectType[float32](t, mod.FieldTypeFloat32, false)
	expectType[float64](t, mod.FieldTypeFloat64, false)
}
