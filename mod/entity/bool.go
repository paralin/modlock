package entity

import "github.com/paralin/modlock/mod"

// Bool is a boolean field.
type Bool struct{ Field }

// Get reads the field.
func (f Bool) Get() (bool, error) { return read[bool](f.Field, mod.FieldTypeBool) }

// Set writes the field.
func (f Bool) Set(value bool) error { return f.write(mod.FieldTypeBool, value) }
