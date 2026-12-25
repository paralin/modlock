package entity

import "github.com/paralin/modlock/mod"

// BoolList is a field that holds a list of booleans.
type BoolList struct{ Field }

// Get reads the elements.
func (f BoolList) Get() ([]bool, error) { return readList[bool](f.Field, mod.FieldTypeBool) }

// Set replaces the elements, growing the list when it holds fewer.
func (f BoolList) Set(values []bool) error { return writeList(f.Field, mod.FieldTypeBool, values) }
