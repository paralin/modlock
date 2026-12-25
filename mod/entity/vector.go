package entity

import "github.com/paralin/modlock/mod"

// Vector is a position or direction field.
type Vector struct{ Field }

// Get reads the field.
func (f Vector) Get() (*mod.Vector, error) {
	return read[*mod.Vector](f.Field, mod.FieldTypeVector)
}

// Set writes the field.
func (f Vector) Set(value *mod.Vector) error { return f.write(mod.FieldTypeVector, value) }
