// Command modlock-lightbake lights a map in place of the map compiler's own
// lighting tool. The compiler runs it with -script and the path of the script
// it wrote beside the scene.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/paralin/modlock/internal/lightbake"
	"github.com/paralin/modlock/internal/vulkan"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "modlock-lightbake:", err)
		os.Exit(1)
	}
}

func run() error {
	// Read the flags this tool knows; the compiler passes others.
	flags := flag.NewFlagSet("modlock-lightbake", flag.ExitOnError)
	script := flags.String("script", "", "the lighting script to run")
	draft := flags.Bool("draft", false, "bake a quick look instead of the final light")
	gpu := flags.String("gpu", "", "use the GPU whose name contains this")
	table := flags.String("materials", "", "a JSON file of each material's color and glow")
	poses := flags.String("poses", "", "draw the lit map from this file's cameras instead of writing its light")
	out := flags.String("out", ".", "the directory to draw to")
	exposure := flags.Float64("exposure", 1, "the cameras' exposure")
	if err := flags.Parse(os.Args[1:]); err != nil {
		return err
	}
	began := time.Now()
	parsed, err := lightbake.ReadScript(*script)
	if err != nil {
		return err
	}
	materials := lightbake.Table{}
	if *table != "" {
		if materials, err = lightbake.ReadTable(*table); err != nil {
			return err
		}
	}

	// Light it.
	device, err := vulkan.Open(*gpu)
	if err != nil {
		return err
	}
	defer device.Close()
	quality := lightbake.Final
	if *draft {
		quality = lightbake.Draft
	}
	dir := filepath.Dir(*script)
	b, err := lightbake.Open(device, dir, parsed, materials, quality, os.Stdout)
	if err != nil {
		return err
	}
	if *poses != "" {
		cameras, err := lightbake.ReadPoses(*poses)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(*out, 0o755); err != nil {
			return err
		}
		for _, pose := range cameras {
			picture, err := b.View(pose, 1280, 720, 59, *exposure)
			if err != nil {
				return err
			}
			if err := lightbake.SavePNG(filepath.Join(*out, pose.Name+".png"), picture); err != nil {
				return err
			}
		}
		fmt.Printf("%-10s %6.2fs  %d cameras\n", "viewed", time.Since(began).Seconds(), len(cameras))
	} else if err := b.Write(dir, parsed, quality); err != nil {
		return err
	}
	fmt.Printf("%-10s %6.2fs\n", "total", time.Since(began).Seconds())
	return nil
}
