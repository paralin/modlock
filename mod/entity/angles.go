package entity

import "github.com/paralin/modlock/mod"

// Angles is a rotation field, which the host reads as a vector of pitch, yaw
// and roll.
type Angles struct{ Field }

// Get reads the field.
func (f Angles) Get() (*mod.Angles, error) {
	value, err := read[*mod.Vector](f.Field, mod.FieldTypeVector)
	return &mod.Angles{Pitch: value.GetX(), Yaw: value.GetY(), Roll: value.GetZ()}, err
}

// Set writes the field.
func (f Angles) Set(value *mod.Angles) error {
	return f.write(mod.FieldTypeVector, &mod.Vector{X: value.GetPitch(), Y: value.GetYaw(), Z: value.GetRoll()})
}
