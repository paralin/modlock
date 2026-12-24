package lightbake

import (
	"encoding/json"
	"os"

	"github.com/pkg/errors"
)

// Rig is light a map's author adds for the bake alone. The game never sees
// these lights, so a map can have thousands of them at no cost to a frame.
type Rig struct {
	// Lights are the added lights.
	Lights []RigLight `json:"lights"`
	// Sky replaces the even light of the sky, when given.
	Sky *vec3 `json:"sky,omitempty"`
	// Reflections are the places the map's cube maps are drawn from, in the
	// order of its cube map and light probe entities, when given. Otherwise
	// the baker takes each light probe volume's.
	Reflections []vec3 `json:"reflections,omitempty"`
}

// ReadRig reads a rig from a JSON file.
func ReadRig(path string) (*Rig, error) {
	// Read the file.
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	// Decode it, naming the file in any error.
	rig := &Rig{}
	if err := json.Unmarshal(data, rig); err != nil {
		return nil, errors.Wrap(err, path)
	}
	return rig, nil
}

// Add adds a rig's lights to the scene.
func (s *Scene) Add(rig *Rig) error {
	if rig.Sky != nil {
		s.sky = *rig.Sky
	}
	for i := range rig.Lights {
		l, err := rig.Lights[i].light()
		if err != nil {
			return errors.Wrapf(err, "light %d", i)
		}
		s.lights = append(s.lights, l)
	}
	return nil
}
