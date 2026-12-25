package entity

import "github.com/paralin/modlock/mod"

// VectorList is a field that holds a list of positions or directions.
type VectorList struct{ Field }

// Get reads the elements.
func (f VectorList) Get() ([]*mod.Vector, error) {
	return readList[*mod.Vector](f.Field, mod.FieldTypeVector)
}

// Set replaces the elements, growing the list when it holds fewer.
func (f VectorList) Set(values []*mod.Vector) error {
	return writeList(f.Field, mod.FieldTypeVector, values)
}
