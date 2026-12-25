package entity

import "github.com/paralin/modlock/mod"

// Text is a string field, which the host can read but not write.
type Text struct{ Field }

// Get reads the field.
func (f Text) Get() (string, error) { return read[string](f.Field, mod.FieldTypeString) }
