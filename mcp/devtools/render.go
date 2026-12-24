package devtools

import (
	"context"
	"os"
	"slices"

	"github.com/paralin/modlock/mcp"
)

// maxInline is the most pictures a render returns in its result.
const maxInline = 8

// Render describes pictures to draw from the game's files. A zero number takes
// the default of modlock studio render.
type Render struct {
	// Models names models by archive path or pattern, each drawn from every
	// one of Views.
	Models []string
	// Views are where to look at a model from, as NAME:YAW:PITCH.
	Views []string
	// Turntable is how many more views to draw evenly around each model.
	Turntable int
	// Size is the longer side of a model's picture.
	Size int
	// Tint colors the models, as six hexadecimal digits.
	Tint string
	// Map names a map to draw instead, from each of Poses.
	Map string
	// Poses are the cameras in the map, as NAME:X:Y:Z:PITCH:YAW:ROLL with an
	// optional :FOV.
	Poses []string
	// Width is the width of a map's picture.
	Width int
	// Height is the height of a map's picture.
	Height int
	// Out is the directory that takes the pictures.
	Out string
}

// renderArgs are studio_render's arguments.
type renderArgs struct {
	// Models names models by path or pattern, as in Render.
	Models []string `json:"models,omitempty" doc:"Models by path in the game's archive, or a pattern such as models/props_street/*.vmdl_c, where * stops at a slash. NAME=MODEL names a model's pictures."`
	// Views are where to look at each model from, or empty for the defaults.
	Views []string `json:"views,omitempty" doc:"Where to look at each model from, as NAME:YAW:PITCH in degrees. Yaw 0 looks at its front. Default: left:35:15 and right:-35:15."`
	// Turntable is how many more views to draw around each model.
	Turntable int `json:"turntable,omitempty" min:"1" max:"360" doc:"Also draw this many views evenly around each model."`
	// Size is a model picture's longer side, or zero for the default.
	Size int `json:"size,omitempty" min:"16" max:"8192" doc:"A model picture's longer side in pixels. Default: 1024."`
	// Tint is the models' color, or empty for the default.
	Tint string `json:"tint,omitempty" doc:"The models' color as six hexadecimal digits. Default: ffffff."`
	// Map is a map to draw instead of models, or empty.
	Map string `json:"map,omitempty" doc:"Draw this map instead of models: an installed map's name, such as dl_midtown, or a map's .vpk file."`
	// Poses are the cameras in the map.
	Poses []string `json:"poses,omitempty" doc:"The cameras in the map, as NAME:X:Y:Z:PITCH:YAW:ROLL with an optional :FOV, as client_camera reports them."`
	// Width is a map picture's width, or zero for the default.
	Width int `json:"width,omitempty" min:"1" max:"8192" doc:"A map picture's width in pixels. Default: 1920."`
	// Height is a map picture's height, or zero for the default.
	Height int `json:"height,omitempty" min:"1" max:"8192" doc:"A map picture's height in pixels. Default: 1080."`
	// Out is the directory to save the pictures to, or empty to return them.
	Out string `json:"out,omitempty" doc:"The directory to save the pictures to, instead of returning them. Needed for more than 8."`
}

// studioRender draws pictures of the game's files.
func (t *Tools) studioRender(ctx context.Context, args renderArgs) (*mcp.Result, error) {
	// Draw one job at a time, since each fills the GPU.
	end, err := t.render.take(ctx)
	if err != nil {
		return nil, err
	}
	defer end()
	job := Render{
		Models: args.Models, Views: args.Views, Turntable: args.Turntable, Size: args.Size, Tint: args.Tint,
		Map: args.Map, Poses: args.Poses, Width: args.Width, Height: args.Height, Out: args.Out,
	}

	// Pictures to return pass through a directory of their own.
	most := 0
	if args.Out == "" {
		if job.Out, err = os.MkdirTemp("", "modlock-pictures-"); err != nil {
			return nil, err
		}
		defer os.RemoveAll(job.Out)
		most = maxInline
	}
	pictures, err := t.config.Render(ctx, job, most)
	if err != nil {
		return nil, err
	}

	// Describe them, attaching those not saved.
	var result *mcp.Result
	if args.Out == "" {
		result, err = attach(pictures)
	} else {
		result, err = mcp.JSON(pictures)
	}
	if err != nil {
		return nil, err
	}
	result.IsError = slices.ContainsFunc(pictures, func(p Picture) bool { return p.Error != "" })
	return result, nil
}
