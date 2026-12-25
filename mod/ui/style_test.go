package ui

import (
	"reflect"
	"testing"
)

// setField gives one field of a style a value that is not its zero value, of
// size n.
func setField(t *testing.T, field reflect.Value, n int) {
	t.Helper()
	switch value := field.Addr().Interface().(type) {
	case *Length:
		*value = Px(float32(n))
	case *Edges:
		*value = Edges{float32(n)}
	case *[]float32:
		*value = []float32{float32(n), float32(n)}
	case **float32:
		*value = new(float32(n))
	default:
		switch field.Kind() {
		case reflect.String:
			field.SetString(string(rune('a' + n)))
		case reflect.Bool:
			field.SetBool(true)
		case reflect.Float32:
			field.SetFloat(float64(n))
		case reflect.Int32:
			field.SetInt(int64(n))
		case reflect.Pointer:
			field.Set(reflect.New(field.Type().Elem()))
		default:
			t.Fatalf("a style field of type %s has no test value", field.Type())
		}
	}
}

// TestMergeCarriesEveryField takes each field from the later style when it sets
// one and from the earlier otherwise, so a field added to Style is not dropped.
func TestMergeCarriesEveryField(t *testing.T) {
	for i := range reflect.TypeFor[Style]().NumField() {
		var base, over Style
		setField(t, reflect.ValueOf(&base).Elem().Field(i), 1)
		setField(t, reflect.ValueOf(&over).Elem().Field(i), 2)
		name := reflect.TypeFor[Style]().Field(i).Name
		if got := base.Merge(over); !reflect.DeepEqual(got, over) {
			t.Errorf("%s set by both merges as %+v", name, got)
		}
		if got := base.Merge(Style{}); !reflect.DeepEqual(got, base) {
			t.Errorf("%s set by the earlier alone merges as %+v", name, got)
		}
		if got := (Style{}).Merge(over); !reflect.DeepEqual(got, over) {
			t.Errorf("%s set by the later alone merges as %+v", name, got)
		}
	}
}
