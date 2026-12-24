package render

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/internal/studio"
	"github.com/pkg/errors"
)

// listModels opens the game's assets and lists a shot of each model named at
// each view.
func listModels(ctx context.Context, out *output.Printer, options Options) (*job, error) {
	// Read the model tint before opening the archive or starting a browser.
	tintText := strings.TrimPrefix(options.Tint, "#")
	tintColor, tintErr := strconv.ParseUint(tintText, 16, 24)
	if tintErr != nil || len(tintText) != 6 {
		return nil, errors.New("tint must be six hexadecimal RGB digits")
	}
	tint := []float32{float32((tintColor>>16)&255) / 255, float32((tintColor>>8)&255) / 255, float32(tintColor&255) / 255}

	// Read the views and the models' names and patterns.
	views, err := readViews(options.Views, options.Turntable, options.TurntablePitch)
	if err != nil {
		return nil, err
	}
	targets := slices.Clone(options.Models)
	if file := options.List; file != "" {
		listed, err := readList(file)
		if err != nil {
			return nil, err
		}
		targets = append(targets, listed...)
	}
	if len(targets) == 0 {
		return nil, errors.New("name at least one model, or a map with --map")
	}

	// Open the archive and find every model.
	work, err := openJob(ctx, out)
	if err != nil {
		return nil, err
	}
	models, err := matchModels(work.assets, targets)
	if err != nil {
		return nil, err
	}

	// List a shot for each model at each view.
	for _, model := range models {
		for _, view := range views {
			work.add(&studio.Shot{Subject: &studio.Shot_Model{Model: &studio.ModelShot{
				Model:  model.path,
				Tint:   tint,
				Yaw:    view.yaw,
				Pitch:  view.pitch,
				Fov:    float32(options.Fov),
				Size:   uint32(options.Size),
				Margin: float32(options.Margin),
			}}}, Picture{filepath.Join(options.Dir, model.name+"-"+view.name+".png"), model.path})
		}
	}
	return work, nil
}

// view is one camera position around a model.
type view struct {
	name       string
	yaw, pitch float32
}

// readViews reads the --view flags, or the default pair, then adds n
// turntable views at pitch.
func readViews(flags []string, n int, pitch float64) ([]view, error) {
	// Read the flags.
	if len(flags) == 0 && n == 0 {
		flags = []string{"left:35:15", "right:-35:15"}
	}
	var views []view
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
		views = append(views, view{parts[0], float32(yaw), float32(p)})
	}

	// Circle the model.
	for i := range n {
		yaw := float32(360 * i / n)
		views = append(views, view{fmt.Sprintf("yaw%03.0f", yaw), yaw, float32(pitch)})
	}
	return views, nil
}

// readList reads the models a list file names, one per line, skipping
// blank lines and comments.
func readList(file string) ([]string, error) {
	// Open the file.
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	// Take each line up to its comment.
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

// model is a model to draw and the name its pictures take.
type model struct{ name, path string }

// matchModels finds the models each [NAME=]MODEL target names. A named
// target must match one model; a pattern's models take their file names.
func matchModels(assets *studio.Assets, targets []string) ([]model, error) {
	var models []model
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
			models = append(models, model{name, p})
		}
	}
	return models, nil
}
