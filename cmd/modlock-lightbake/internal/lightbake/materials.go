package lightbake

import (
	"encoding/json"
	"os"
)

// Material is what a surface does to light.
type Material struct {
	// Albedo is the share of the light it sends back, by linear color.
	Albedo vec3 `json:"albedo"`
	// Emission is the light it gives off by itself.
	Emission vec3 `json:"emission"`
	// Transparent lets light through as if the surface were not there.
	Transparent bool `json:"transparent,omitempty"`
}

// Materials finds what each material, named by its path, does to light.
type Materials interface {
	// Material returns the material named, which is never nil.
	Material(name string) *Material
}

// Table is materials by name; one it lacks is a middle gray.
type Table map[string]*Material

// gray is a material nothing is known about.
var gray = &Material{Albedo: vec3{0.4, 0.4, 0.4}}

// Material returns the material named.
func (t Table) Material(name string) *Material {
	if m, ok := t[name]; ok {
		return m
	}
	return gray
}

// ReadTable reads materials from a JSON file.
func ReadTable(path string) (Table, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	t := Table{}
	return t, json.Unmarshal(data, &t)
}
