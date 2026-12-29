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

	"github.com/paralin/modlock/cmd/modlock-lightbake/internal/lightbake"
	"github.com/paralin/modlock/cmd/modlock-lightbake/internal/lightbake/vulkan"
	"github.com/pkg/errors"
)

// variable is the environment variable that holds more flags.
const variable = "MODLOCK_LIGHTBAKE"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "modlock-lightbake:", err)
		os.Exit(1)
	}
}

// options are this tool's flags.
type options struct {
	script    string
	draft     bool
	bvh       bool
	gpu       string
	materials string
	lights    string
	poses     string
	out       string
	exposure  float64
}

// parse reads the options from the variable first, so a build can set them
// although the compiler writes the command line.
func parse() (*options, error) {
	// Name the scene and how to light it.
	o := &options{}
	flags := flag.NewFlagSet("modlock-lightbake", flag.ContinueOnError)
	flags.StringVar(&o.script, "script", "", "the lighting script to run")
	flags.BoolVar(&o.draft, "draft", false, "bake a quick look instead of the final light")
	flags.BoolVar(&o.bvh, "bvh", false, "trace rays with the compute BVH instead of hardware ray queries")
	flags.StringVar(&o.gpu, "gpu", "", "use the GPU whose name contains this")
	flags.StringVar(&o.materials, "materials", "", "a JSON file of each material's color and glow, instead of the game's materials")
	flags.StringVar(&o.lights, "lights", "", "a JSON file of lights to add to the map's own, and of where its reflections are drawn from")

	// Name the cameras of a picture.
	flags.StringVar(&o.poses, "poses", "", "draw the lit map from this file's cameras instead of writing its light")
	flags.StringVar(&o.out, "out", ".", "the directory to draw to")
	flags.Float64Var(&o.exposure, "exposure", 1, "the cameras' exposure")

	// Nothing can be lit without a script.
	if err := flags.Parse(append(strings.Fields(os.Getenv(variable)), known(flags, os.Args[1:])...)); err != nil {
		return nil, err
	}
	if o.script == "" {
		return nil, errors.New("name the lighting script with -script")
	}
	return o, nil
}

// run lights the scene the options name.
func run() error {
	// Read the scene's script.
	o, err := parse()
	if err != nil {
		return err
	}
	began := time.Now()
	script, err := lightbake.ReadScript(o.script)
	if err != nil {
		return err
	}

	// Read its materials and added lights.
	dir := filepath.Dir(o.script)
	materials, err := o.readMaterials(dir)
	if err != nil {
		return err
	}
	rig := &lightbake.Rig{}
	if o.lights != "" {
		if rig, err = lightbake.ReadRig(o.lights); err != nil {
			return err
		}
	}

	// Light it.
	device, err := vulkan.OpenMode(o.gpu, o.bvh)
	if err != nil {
		return err
	}
	defer device.Close()
	quality := lightbake.Final
	if o.draft {
		quality = lightbake.Draft
	}
	baker, err := lightbake.Open(device, dir, script, materials, rig, quality, os.Stdout)
	if err != nil {
		return err
	}

	// Draw it, or write its light beside the scene.
	if o.poses != "" {
		err = o.draw(baker, began)
	} else {
		err = baker.Write(dir, script, rig, quality)
	}
	if err != nil {
		return err
	}
	fmt.Printf("%-10s %6.2fs\n", "total", time.Since(began).Seconds())
	return nil
}

// readMaterials opens the materials of the scene in dir: the table's, or the
// game's.
func (o *options) readMaterials(dir string) (lightbake.Materials, error) {
	if o.materials != "" {
		return lightbake.ReadTable(o.materials)
	}
	return lightbake.OpenGameMaterials(gameFolders(dir)...)
}

// draw draws the lit map from each camera of the poses file and reports the
// time since began.
func (o *options) draw(baker *lightbake.Baker, began time.Time) error {
	// Read the cameras and make room for their pictures.
	cameras, err := lightbake.ReadPoses(o.poses)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(o.out, 0o755); err != nil {
		return err
	}

	// Draw one picture for each.
	for _, pose := range cameras {
		picture, err := baker.View(pose, 1280, 720, 59, o.exposure)
		if err != nil {
			return err
		}
		if err := lightbake.SavePNG(filepath.Join(o.out, pose.Name+".png"), picture); err != nil {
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
	// Find the folder the map compiles into.
	mod, err := filepath.Abs(filepath.Join(scene, ".."))
	if err != nil {
		return nil
	}

	// Add those beside it that hold an archive.
	beside, _ := filepath.Glob(filepath.Join(filepath.Dir(mod), "*", "pak01_dir.vpk"))
	out := []string{mod}
	for _, archive := range beside {
		if folder := filepath.Dir(archive); folder != mod {
			out = append(out, folder)
		}
	}
	return out
}
