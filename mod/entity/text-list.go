package entity

import "github.com/paralin/modlock/mod"

// TextList is a field that holds a list of strings, which the host can read
// but not write.
type TextList struct{ Field }

// Get reads the elements.
func (f TextList) Get() ([]string, error) { return readList[string](f.Field, mod.FieldTypeString) }
