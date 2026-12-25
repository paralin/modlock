package kv3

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
