package kv3

import "strconv"

// Blob is a binary blob: its bytes, or only its size when the payload
// could not be read.
type Blob struct {
	// Size is the blob's length in bytes.
	Size int
	// Data is the blob's bytes, nil when the payload was unreadable.
	Data []byte
}

// MarshalJSON writes a blob as its size, so a dump of a resource stays
// readable.
func (b Blob) MarshalJSON() ([]byte, error) {
	return strconv.AppendInt(nil, int64(b.Size), 10), nil
}

// List returns a decoded KeyValues3 array, or nil for any other value.
func List(value any) []any {
	items, _ := value.([]any)
	return items
}

// Number returns a decoded KeyValues3 numeric value as a float64, or 0 for
// non-numeric values.
func Number(value any) float64 {
	switch v := value.(type) {
	case int64:
		return float64(v)
	case uint64:
		return float64(v)
	case float64:
		return v
	}
	return 0
}
