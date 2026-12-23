package lightbake

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/paralin/modlock/internal/vulkan"
	"github.com/pkg/errors"
)

// Script is what the map compiler asks its lighting tool for.
type Script struct {
	// Size and Tile are the lightmap's size and its texel file's tiles.
	Size, Tile int
	// Seams, Light, Toward and Shadows are the files to read and write.
	Seams, Light, Toward, Shadows string
	// Charts is the debugging image of the charts.
	Charts string
	// Map is the map's name, as its folder under maps has it.
	Map string
	// Volumes are the light probe volumes, in the order the script has them.
	Volumes []ScriptVolume
}

// ScriptVolume is a light probe volume and the files it is written to. Fog is
// set instead of the others on the volume that lights the map's haze.
type ScriptVolume struct {
	Volume
	Light, Shadows, Fog string
	// Number is what the compiler numbers the volume's cube map with, or zero
	// for none.
	Number int
}

// ReadScript reads the commands of a lighting script.
func ReadScript(path string) (*Script, error) {
	text, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	s := &Script{}
	var volume *ScriptVolume
	for number, line := range strings.Split(string(text), "\n") {
		// Split the command from its arguments.
		if path := strings.TrimSpace(strings.TrimPrefix(line, "//")); s.Map == "" && path != line && strings.HasSuffix(path, ".vmap") {
			s.Map = strings.TrimPrefix(strings.TrimSuffix(filepath.ToSlash(path), ".vmap"), "maps/")
		}
		fields := strings.Fields(line)
		if len(fields) == 0 || strings.HasPrefix(fields[0], "//") {
			continue
		}
		var numbers []float32
		for _, field := range fields[1:] {
			n, err := strconv.ParseFloat(field, 32)
			if err != nil {
				break
			}
			numbers = append(numbers, float32(n))
		}
		need := func(n int) error {
			if len(numbers) < n {
				return errors.Errorf("%s line %d: %s needs %d numbers", filepath.Base(path), number+1, fields[0], n)
			}
			return nil
		}
		argument := ""
		if len(fields) > 1 {
			argument = fields[1]
		}

		// Keep what shapes the output; how the tool gets there is its own.
		err := error(nil)
		switch fields[0] {
		case "lightmap_image_gpu":
			if err = need(3); err == nil {
				s.Size, s.Tile = int(numbers[0]), int(numbers[2])
			}
		case "uber_weld":
			s.Seams = argument
		case "lightmap_image_write_sh2":
			s.Light = argument
		case "lightmap_image_write_sh2_lum":
			s.Toward = argument
		case "lightmap_image_write_direct_light_shadows":
			s.Shadows = argument
		case "lightmap_image_write_chart_color":
			s.Charts = argument
		case "lpv_cells":
			if err = need(3); err == nil {
				s.Volumes = append(s.Volumes, ScriptVolume{})
				volume = &s.Volumes[len(s.Volumes)-1]
				volume.Cells = [3]int{int(numbers[0]), int(numbers[1]), int(numbers[2])}
			}
		case "lpv_box", "lpv_local_to_world", "lpv_image_write_ambientcube", "lpv_image_write_direct_light_shadows", "lpv_image_write_fog":
			if volume == nil {
				return nil, errors.Errorf("%s line %d: %s comes before lpv_cells", filepath.Base(path), number+1, fields[0])
			}
			switch fields[0] {
			case "lpv_box":
				if err = need(6); err == nil {
					volume.Low, volume.High = vec3(numbers[:3]), vec3(numbers[3:6])
				}
			case "lpv_local_to_world":
				if err = need(12); err == nil {
					volume.Place = numbers[:12]
				}
			case "lpv_image_write_ambientcube":
				volume.Light = argument // the last write is the finished one
				volume.Number = cubeNumber(argument)
			case "lpv_image_write_fog":
				volume.Fog = argument
			default:
				volume.Shadows = argument
			}
		}
		if err != nil {
			return nil, err
		}
	}
	return s, nil
}

// cubeNumber returns the number in the name of a volume's light file, which
// its cube map shares, or zero for a name without one.
func cubeNumber(name string) int {
	_, rest, _ := strings.Cut(name, "lpv_")
	digits, _, _ := strings.Cut(rest, "_")
	n, _ := strconv.Atoi(digits)
	return n
}

// Open loads the scene beside a script, adds a rig's lights and lights it.
func Open(device *vulkan.Device, dir string, script *Script, materials Materials, rig *Rig, q Quality, log io.Writer) (*Baker, error) {
	began := time.Now()
	scene, err := Load(dir, script.Size, script.Tile, materials)
	if err != nil {
		return nil, err
	}
	if err := scene.Add(rig); err != nil {
		return nil, err
	}
	fmt.Fprintf(log, "%-10s %6.2fs\n", "read", time.Since(began).Seconds())
	b, err := NewBaker(device, scene, log)
	if err != nil {
		return nil, err
	}
	return b, b.Light(q)
}

// Write writes the files a script asks for, after Open, and the reflections
// the compiler leaves to the game.
func (b *Baker) Write(dir string, script *Script, rig *Rig, q Quality) error {
	// Finish the lightmap.
	began := time.Now()
	in := func(name string) string { return filepath.Join(dir, filepath.Base(name)) }
	if script.Light != "" {
		m, err := b.Lightmap()
		if err != nil {
			return err
		}
		if script.Seams != "" {
			if err := m.Weld(in(script.Seams)); err != nil {
				return err
			}
		}
		const gutter = 6
		m.Fill(gutter)
		if err := m.WriteLight(in(script.Light)); err != nil {
			return err
		}
		if script.Toward != "" {
			if err := m.WriteToward(in(script.Toward)); err != nil {
				return err
			}
		}
	}
	for _, name := range []string{script.Shadows, script.Charts} {
		if name == "" {
			continue
		}
		if err := writeWhite(in(name), script.Size, script.Size); err != nil {
			return err
		}
	}
	b.step("wrote", began, "%d by %d", script.Size, script.Size)

	// Light the probe volumes.
	began = time.Now()
	total := 0
	for _, v := range script.Volumes {
		if v.Fog != "" {
			haze := v.Volume.coarser(fogStep)
			probes, err := b.Probes(haze, q)
			if err != nil {
				return err
			}
			total += haze.Cells[0] * haze.Cells[1] * haze.Cells[2]
			if err := WriteFog(in(v.Fog), v.Volume, haze, probes); err != nil {
				return err
			}
			continue
		}
		probes, err := b.Probes(v.Volume, q)
		if err != nil {
			return err
		}
		total += v.Cells[0] * v.Cells[1] * v.Cells[2]
		if err := WriteVolume(in(v.Light), v.Volume, probes); err != nil {
			return err
		}
		if v.Shadows != "" {
			if err := writeWhite(in(v.Shadows), v.Cells[0]*v.Cells[2], v.Cells[1]); err != nil {
				return err
			}
		}
	}
	b.step("probes", began, "%d in %d volumes", total, len(script.Volumes))

	// Draw what the map's metal and polish reflect.
	return b.WriteReflections(dir, script, rig.Reflections, q)
}
