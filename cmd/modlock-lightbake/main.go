// Command modlock-lightbake lights a map in place of the map compiler's own
// lighting tool. The compiler runs it with -script and the path of the script
// it wrote beside the scene.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/paralin/modlock/internal/lightbake"
	"github.com/paralin/modlock/internal/vulkan"
	"github.com/pkg/errors"
)

// variable is the environment variable that holds more flags.
const variable = "MODLOCK_LIGHTBAKE"

// main runs the tool and exits 1 when it fails.
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "modlock-lightbake:", err)
		os.Exit(1)
	}
}

// run lights the map the flags name, and writes its light or draws it.
func run() error {
	// Read this tool's own flags, from the variable first, so a build can set
	// them although the compiler writes the command line.
	flags := flag.NewFlagSet("modlock-lightbake", flag.ContinueOnError)
	script := flags.String("script", "", "the lighting script to run")
	draft := flags.Bool("draft", false, "bake a quick look instead of the final light")
	bvh := flags.Bool("bvh", false, "trace rays with the compute BVH instead of hardware ray queries")
	gpu := flags.String("gpu", "", "use the GPU whose name contains this")
	table := flags.String("materials", "", "a JSON file of each material's color and glow, instead of the game's materials")
	lights := flags.String("lights", "", "a JSON file of lights to add to the map's own, and of where its reflections are drawn from")
	poses := flags.String("poses", "", "draw the lit map from this file's cameras instead of writing its light")
	out := flags.String("out", ".", "the directory to draw to")
	exposure := flags.Float64("exposure", 1, "the cameras' exposure")

	if err := flags.Parse(append(strings.Fields(os.Getenv(variable)), known(flags, os.Args[1:])...)); err != nil {
		return err
	}
	if *script == "" {
		return errors.New("name the lighting script with -script")
	}

	// Read the script.
	began := time.Now()
	parsed, err := lightbake.ReadScript(*script)
	if err != nil {
		return err
	}
	dir := filepath.Dir(*script)

	// Find the materials and the added lights.
	var materials lightbake.Materials
	if *table != "" {
		materials, err = lightbake.ReadTable(*table)
	} else {
		materials, err = lightbake.OpenGameMaterials(gameFolders(dir)...)
	}
	if err != nil {
		return err
	}
	rig := &lightbake.Rig{}
	if *lights != "" {
		if rig, err = lightbake.ReadRig(*lights); err != nil {
			return err
		}
	}

	// Light it.
	device, err := vulkan.OpenMode(*gpu, *bvh)
	if err != nil {
		return err
	}
	defer device.Close()
	quality := lightbake.Final
	if *draft {
		quality = lightbake.Draft
	}
	b, err := lightbake.Open(device, dir, parsed, materials, rig, quality, os.Stdout)
	if err != nil {
		return err
	}

	// Write its light, or draw it from the cameras.
	if *poses == "" {
		err = b.Write(dir, parsed, rig, quality)
	} else {
		err = view(b, *poses, *out, *exposure, began)
	}
	if err != nil {
		return err
	}
	fmt.Printf("%-10s %6.2fs\n", "total", time.Since(began).Seconds())
	return nil
}

// view draws the lit map from each camera in the file poses to a PNG in out.
func view(b *lightbake.Baker, poses, out string, exposure float64, began time.Time) error {
	// Read the cameras.
	cameras, err := lightbake.ReadPoses(poses)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}

	// Draw from each.
	for _, pose := range cameras {
		picture, err := b.View(pose, 1280, 720, 59, exposure)
		if err != nil {
			return err
		}
		if err := lightbake.SavePNG(filepath.Join(out, pose.Name+".png"), picture); err != nil {
			return err
		}
	}
	fmt.Printf("%-10s %6.2fs  %d cameras\n", "viewed", time.Since(began).Seconds(), len(cameras))
	return nil
}

// known keeps the arguments that are this tool's flags. The compiler passes
// others, which only its own lighting tool has a use for.
func known(flags *flag.FlagSet, arguments []string) []string {
	var out []string
	for i := 0; i < len(arguments); i++ {
		name, _, inline := strings.Cut(strings.TrimLeft(arguments[i], "-"), "=")
		f := flags.Lookup(name)
		if f == nil || !strings.HasPrefix(arguments[i], "-") {
			continue
		}
		out = append(out, arguments[i])
		toggle, _ := f.Value.(interface{ IsBoolFlag() bool })
		if !inline && (toggle == nil || !toggle.IsBoolFlag()) && i+1 < len(arguments) {
			i++
			out = append(out, arguments[i])
		}
	}
	return out
}

// gameFolders are the folders the game around a scene folder reads from: the
// one the map compiles into first, then those beside it.
func gameFolders(scene string) []string {
	mod, err := filepath.Abs(filepath.Join(scene, ".."))
	if err != nil {
		return nil
	}
	beside, _ := filepath.Glob(filepath.Join(filepath.Dir(mod), "*", "pak01_dir.vpk"))
	out := []string{mod}
	for _, archive := range beside {
		if folder := filepath.Dir(archive); folder != mod {
			out = append(out, folder)
		}
	}
	return out
}
