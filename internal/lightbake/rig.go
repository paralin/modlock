package lightbake

import (
	"encoding/json"
	"math"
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

// RigLight is one added light.
type RigLight struct {
	// Kind is "sphere", "panel" or "sun". A sphere shines all around it, or
	// within Cone; a panel shines from its front; a sun shines from far away.
	Kind string `json:"kind"`
	// At is where the light's middle is. A sun has none.
	At vec3 `json:"at"`
	// Toward is the direction the light shines, for a panel, a cone or a sun.
	Toward vec3 `json:"toward"`
	// Color is the light's linear color, and Power how bright a white
	// surface facing the light looks: at any distance for a sun, and at 100
	// units for the others.
	Color vec3    `json:"color"`
	Power float32 `json:"power"`
	// Radius is a sphere's radius, or half a sun's width in degrees. A wider
	// light casts softer shadows.
	Radius float32 `json:"radius"`
	// Size is a panel's width, which is level, and height.
	Size vec2 `json:"size"`
	// Cone is the angles from Toward, in degrees, where the light starts to
	// fade and where it ends. Zero is no cone.
	Cone vec2 `json:"cone"`
	// Range is where the light ends; zero lets it fade by itself.
	Range float32 `json:"range"`
	// Live is a light the map also has as an entity the game draws, so only
	// what it bounces is baked.
	Live bool `json:"live"`
}

// ReadRig reads a rig from a JSON file.
func ReadRig(path string) (*Rig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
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

// light is the light as the shaders read it.
func (r *RigLight) light() (light, error) {
	// Turn the power at the measured distance into the light one unit away.
	const measured = 100
	strength := r.Power * math.Pi
	if r.Kind != "sun" {
		strength *= measured * measured
	}
	l := light{Position: r.At, Color: scale(r.Color, strength), Radius: r.Radius, Range: r.Range, CosInner: -1, CosOuter: -1}
	if r.Live {
		l.BounceOnly = 1
	}

	// Aim it.
	if r.Toward != (vec3{}) {
		l.Direction = unit(r.Toward)
	} else if r.Kind != "sphere" || r.Cone[1] > 0 {
		return l, errors.Errorf("a %s that shines nowhere: give toward", r.Kind)
	}
	if r.Cone[1] > 0 {
		cosine := func(degrees float32) float32 { return float32(math.Cos(float64(degrees) * math.Pi / 180)) }
		l.CosInner, l.CosOuter = cosine(r.Cone[0]), cosine(r.Cone[1])
	}

	// Shape it.
	switch r.Kind {
	case "sphere":
		l.Kind, l.Radius = lightSphere, max(r.Radius, 1)
	case "panel":
		side := cross(vec3{0, 0, 1}, l.Direction)
		if length(side) < 1e-3 {
			side = vec3{1, 0, 0}
		}
		side = unit(side)
		l.Kind, l.Radius = lightRectangle, 0
		l.AxisU, l.AxisV = scale(side, r.Size[0]/2), scale(cross(l.Direction, side), r.Size[1]/2)
	case "sun":
		l.Kind, l.Position = lightDistant, scale(l.Direction, -1)
		l.Radius = float32(math.Tan(float64(r.Radius) * math.Pi / 180))
	default:
		return l, errors.Errorf("no kind of light is called %q", r.Kind)
	}
	return l, nil
}
