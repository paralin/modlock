package entity

import "github.com/paralin/modlock/mod"

// List is a field that holds a list of numbers, or of handles as the numbers
// the host reads them as. A list field is a CUtlVector of the game, such as
// the banned heroes of CCitadelGameRules.
type List[T Numeric] struct{ Field }

// Get reads the elements.
func (f List[T]) Get() ([]T, error) {
	// Read the elements as the host sends numbers of the type.
	typ, wide := numberType[T]()
	values, err := mod.ReadFieldList(f.Handle, f.ClassName, f.Name, typ)

	// Convert each, leaving zero for one of another type.
	list := make([]T, len(values))
	for i, value := range values {
		if wide {
			number, _ := value.(int64)
			list[i] = T(number)
		} else {
			number, _ := value.(float64)
			list[i] = T(number)
		}
	}
	return list, err
}

// Set replaces the elements, growing the list when it holds fewer.
func (f List[T]) Set(values []T) error {
	// Convert each element to the number the host reads the type as.
	typ, wide := numberType[T]()
	elements := make([]any, len(values))
	for i, value := range values {
		if wide {
			elements[i] = int64(value)
		} else {
			elements[i] = float64(value)
		}
	}

	// Replace the list.
	return mod.WriteFieldList(f.Handle, f.ClassName, f.Name, typ, elements)
}

// readList reads the field as a list of typ and returns each element as T.
func readList[T bool | string | *mod.Vector](f Field, typ mod.FieldType) ([]T, error) {
	values, err := mod.ReadFieldList(f.Handle, f.ClassName, f.Name, typ)
	list := make([]T, len(values))
	for i, value := range values {
		list[i], _ = value.(T)
	}
	return list, err
}

// writeList replaces the field's elements, each written as typ.
func writeList[T bool | *mod.Vector](f Field, typ mod.FieldType, values []T) error {
	elements := make([]any, len(values))
	for i, value := range values {
		elements[i] = value
	}
	return mod.WriteFieldList(f.Handle, f.ClassName, f.Name, typ, elements)
}
