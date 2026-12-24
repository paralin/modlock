package render

// Options describe the pictures to draw.
type Options struct {
	// Models are the models to draw, as [NAME=]MODEL words.
	Models []string
	// List is a file that names more models, or empty.
	List string
	// Views are the cameras around each model, as NAME:YAW:PITCH words.
	Views []string
	// Turntable is how many more views circle each model.
	Turntable int
	// TurntablePitch is the turntable views' pitch in degrees.
	TurntablePitch float64
	// Fov is the vertical field of view for a model, in degrees.
	Fov float64
	// Margin is the empty border around a model, as a fraction of the longer
	// side.
	Margin float64
	// Size is the longer side of a model's picture, in pixels.
	Size int
	// Tint is a model's color as six hexadecimal RGB digits.
	Tint string
	// Map is the map to draw instead of models, or empty.
	Map string
	// Poses are the cameras in the map, as NAME:X:Y:Z:PITCH:YAW:ROLL[:FOV]
	// words.
	Poses []string
	// PosesFile is a file that names more poses, or empty.
	PosesFile string
	// Width is the width of a map's picture, in pixels.
	Width int
	// Height is the height of a map's picture, in pixels.
	Height int
	// Exposure brightens a map's picture, in stops.
	Exposure float64
	// Dir takes the pictures.
	Dir string
	// Browser is the Chromium to draw in, empty to find one, or none to print
	// the page's address instead.
	Browser string
	// Port is the loopback port that serves the page, or zero for a free one.
	Port int
	// Most refuses a job of more shots, unless zero.
	Most int
}

// Defaults are the options of a command with no flags.
func Defaults() Options {
	return Options{TurntablePitch: 15, Fov: 30, Margin: 0.04, Size: 1024, Tint: "ffffff", Width: 1920, Height: 1080, Dir: "."}
}
