package studio

import (
	"bufio"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/pkg/errors"
)

// Models describes pictures of models, each drawn alone.
type Models struct {
	// Targets are the models, each [NAME=]MODEL.
	Targets []string
	// List is a file of more targets, or empty.
	List string
	// Views are the camera's places, each NAME:YAW:PITCH.
	Views []string
	// Turntable is how many more views to draw evenly around each model.
	Turntable int
	// TurntablePitch is those views' pitch in degrees.
	TurntablePitch float64
	// Fov is the camera's vertical field of view in degrees.
	Fov float64
	// Size is a picture's longer side in pixels.
	Size int
	// Margin is a picture's empty border as a fraction of its longer side.
	Margin float64
	// Tint is the models' color as six hexadecimal digits.
	Tint string
}

// Pictures lists a picture of each model at each view, saved in dir. It checks
// the rest before it opens the game's assets.
func (m *Models) Pictures(open Open, dir string) ([]Picture, error) {
	// Read the tint, the views and the models' names and patterns.
	tint, err := readTint(m.Tint)
	if err != nil {
		return nil, err
	}
	views, err := renderViews(m.Views, m.Turntable, m.TurntablePitch)
	if err != nil {
		return nil, err
	}
	targets := m.Targets
	if m.List != "" {
		listed, err := readRenderList(m.List)
		if err != nil {
			return nil, err
		}
		targets = append(targets, listed...)
	}
	if len(targets) == 0 {
		return nil, errors.New("name at least one model, or a map with --map")
	}

	// Find every model.
	assets, err := open()
	if err != nil {
		return nil, err
	}
	models, err := matchModels(assets, targets)
	if err != nil {
		return nil, err
	}

	// Draw each model at each view.
	var pictures []Picture
	for _, model := range models {
		for _, view := range views {
			shot := &Shot{Subject: &Shot_Model{Model: &ModelShot{
				Model:  model.path,
				Tint:   tint,
				Yaw:    view.yaw,
				Pitch:  view.pitch,
				Fov:    float32(m.Fov),
				Size:   uint32(m.Size),
				Margin: float32(m.Margin),
			}}}
			pictures = append(pictures, Picture{Shot: shot, File: filepath.Join(dir, model.name+"-"+view.name+".png"), Subject: model.path})
		}
	}
	return pictures, nil
}

// readTint reads six hexadecimal RGB digits, after an optional #, as a color
// of fractions.
func readTint(text string) ([]float32, error) {
	// Read one number, whose bytes are the parts.
	text = strings.TrimPrefix(text, "#")
	color, err := strconv.ParseUint(text, 16, 24)
	if err != nil || len(text) != 6 {
		return nil, errors.New("tint must be six hexadecimal RGB digits")
	}
	return []float32{float32(color>>16) / 255, float32((color>>8)&255) / 255, float32(color&255) / 255}, nil
}

// renderView is one camera position around a model.
type renderView struct {
	// name ends the picture's file name.
	name string
	// yaw and pitch turn the camera, in degrees.
	yaw, pitch float32
}

// renderViews reads the --view flags, or the default pair, then adds n
// turntable views at pitch.
func renderViews(flags []string, n int, pitch float64) ([]renderView, error) {
	// Read each view.
	if len(flags) == 0 && n == 0 {
		flags = []string{"left:35:15", "right:-35:15"}
	}
	var views []renderView
	for _, flag := range flags {
		parts := strings.Split(flag, ":")
		if len(parts) != 3 || parts[0] == "" {
			return nil, errors.Errorf("view %q is not NAME:YAW:PITCH", flag)
		}
		yaw, err := strconv.ParseFloat(parts[1], 32)
		if err != nil {
			return nil, errors.Wrapf(err, "view %q", flag)
		}
		p, err := strconv.ParseFloat(parts[2], 32)
		if err != nil {
			return nil, errors.Wrapf(err, "view %q", flag)
		}
		views = append(views, renderView{parts[0], float32(yaw), float32(p)})
	}

	// Add the turntable's.
	for i := range n {
		yaw := float32(360 * i / n)
		views = append(views, renderView{fmt.Sprintf("yaw%03.0f", yaw), yaw, float32(pitch)})
	}
	return views, nil
}

// readRenderList reads the models a list file names, one per line, skipping
// blank lines and comments.
func readRenderList(file string) ([]string, error) {
	// Open the list.
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	// Read its lines.
	var targets []string
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line, _, _ := strings.Cut(scanner.Text(), "#")
		if line = strings.TrimSpace(line); line != "" {
			targets = append(targets, line)
		}
	}
	return targets, scanner.Err()
}

// renderModel is a model to draw and the name its pictures take.
type renderModel struct {
	// name starts the names of its pictures.
	name string
	// path is the model in the archive.
	path string
}

// matchModels finds the models each [NAME=]MODEL target names. A named
// target must match one model; a pattern's models take their file names.
func matchModels(assets *Assets, targets []string) ([]renderModel, error) {
	var models []renderModel
	for _, target := range targets {
		name, pattern, named := strings.Cut(target, "=")
		if !named {
			pattern = target
		}
		found, err := assets.Match(pattern)
		if err != nil {
			return nil, errors.Wrapf(err, "model %q", target)
		}
		if len(found) == 0 {
			return nil, errors.Errorf("no model in the archive matches %q", pattern)
		}
		if named && len(found) > 1 {
			return nil, errors.Errorf("%q matches %d models; a named model must match one", target, len(found))
		}
		for _, p := range found {
			if !named {
				name = strings.TrimSuffix(path.Base(p), ".vmdl_c")
			}
			models = append(models, renderModel{name, p})
		}
	}
	return models, nil
}
