package lightbake

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/paralin/modlock/cmd/modlock-lightbake/internal/lightbake/vulkan"
	"github.com/pkg/errors"
)

// Script is what the map compiler asks its lighting tool for.
type Script struct {
	// Size is the lightmap's width and height in texels.
	Size int
	// Tile is the size of the tiles its texel file is stored in.
	Tile int
	// Seams is the file of the seams to weld.
	Seams string
	// Light is the file to write the lightmap's light to.
	Light string
	// Toward is the file to write the light's direction to.
	Toward string
	// Shadows is the file to write the direct light's shadows to.
	Shadows string
	// Charts is the debugging image of the charts.
	Charts string
	// Map is the map's name, as its folder under maps has it.
	Map string
	// Volumes are the light probe volumes, in the order the script has them.
	Volumes []scriptVolume
}

// scriptVolume is a light probe volume and the files it is written to.
type scriptVolume struct {
	Volume
	// Light is the file to write the probes to.
	Light string
	// Shadows is the file to write the direct light's shadows to.
	Shadows string
	// Fog is set instead of the others on the volume that lights the map's
	// haze.
	Fog string
	// Number is what the compiler numbers the volume's cube map with, or zero
	// for none.
	Number int
}

// ReadScript reads the commands of a lighting script.
func ReadScript(path string) (*Script, error) {
	// Run each line, naming the one that fails.
	text, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	s := &Script{}
	for number, line := range strings.Split(string(text), "\n") {
		// A comment names the map.
		if path := strings.TrimSpace(strings.TrimPrefix(line, "//")); s.Map == "" && path != line && strings.HasSuffix(path, ".vmap") {
			s.Map = strings.TrimPrefix(strings.TrimSuffix(filepath.ToSlash(path), ".vmap"), "maps/")
		}

		// Any other line is a command.
		fields := strings.Fields(line)
		if len(fields) == 0 || strings.HasPrefix(fields[0], "//") {
			continue
		}
		if err := s.run(command{name: fields[0], arguments: fields[1:]}); err != nil {
			return nil, errors.Errorf("%s line %d: %s %v", filepath.Base(path), number+1, fields[0], err)
		}
	}
	return s, nil
}

// command is one line of a lighting script.
type command struct {
	// name is the line's first word.
	name string
	// arguments are the words after it.
	arguments []string
}

// argument returns the command's first argument, or nothing without any.
func (c command) argument() string {
	if len(c.arguments) == 0 {
		return ""
	}
	return c.arguments[0]
}

// numbers returns the first n arguments, which must be numbers.
func (c command) numbers(n int) ([]float32, error) {
	var numbers []float32
	for _, argument := range c.arguments {
		number, err := strconv.ParseFloat(argument, 32)
		if err != nil || len(numbers) == n {
			break
		}
		numbers = append(numbers, float32(number))
	}
	if len(numbers) < n {
		return nil, errors.Errorf("needs %d numbers", n)
	}
	return numbers, nil
}

// run keeps what a command says about the output; how the tool gets there is
// its own.
func (s *Script) run(c command) error {
	switch c.name {
	case "lightmap_image_gpu":
		numbers, err := c.numbers(3)
		if err != nil {
			return err
		}
		s.Size, s.Tile = int(numbers[0]), int(numbers[2])
	case "uber_weld":
		s.Seams = c.argument()
	case "lightmap_image_write_sh2":
		s.Light = c.argument()
	case "lightmap_image_write_sh2_lum":
		s.Toward = c.argument()
	case "lightmap_image_write_direct_light_shadows":
		s.Shadows = c.argument()
	case "lightmap_image_write_chart_color":
		s.Charts = c.argument()
	case "lpv_cells":
		numbers, err := c.numbers(3)
		if err != nil {
			return err
		}
		s.Volumes = append(s.Volumes, scriptVolume{Volume: Volume{Cells: [3]int{int(numbers[0]), int(numbers[1]), int(numbers[2])}}})
	case "lpv_box", "lpv_local_to_world", "lpv_image_write_ambientcube", "lpv_image_write_direct_light_shadows", "lpv_image_write_fog":
		if len(s.Volumes) == 0 {
			return errors.New("comes before lpv_cells")
		}
		return s.Volumes[len(s.Volumes)-1].run(c)
	}
	return nil
}

// run keeps what a command says about the volume.
func (v *scriptVolume) run(c command) error {
	switch c.name {
	case "lpv_box":
		numbers, err := c.numbers(6)
		if err != nil {
			return err
		}
		v.Low, v.High = vec3(numbers[:3]), vec3(numbers[3:])
	case "lpv_local_to_world":
		numbers, err := c.numbers(12)
		if err != nil {
			return err
		}
		v.Place = numbers
	case "lpv_image_write_ambientcube":
		// The last write is the finished one.
		v.Light = c.argument()
		v.Number = cubeNumber(v.Light)
	case "lpv_image_write_direct_light_shadows":
		v.Shadows = c.argument()
	case "lpv_image_write_fog":
		v.Fog = c.argument()
	}
	return nil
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
	// Read the scene and the lights to add.
	began := time.Now()
	scene, err := Load(dir, script.Size, script.Tile, materials)
	if err != nil {
		return nil, err
	}
	if err := scene.Add(rig); err != nil {
		return nil, err
	}
	fmt.Fprintf(log, "%-10s %6.2fs\n", "read", time.Since(began).Seconds())

	// Light it.
	b, err := NewBaker(device, scene, log)
	if err != nil {
		return nil, err
	}
	return b, b.Light(q)
}

// Write writes the files a script asks for, after Open, and the reflections
// the compiler leaves to the game.
func (b *Baker) Write(dir string, script *Script, rig *Rig, q Quality) error {
	in := func(name string) string { return filepath.Join(dir, filepath.Base(name)) }
	if err := b.writeLightmap(in, script); err != nil {
		return err
	}
	if err := b.writeVolumes(in, script.Volumes, q); err != nil {
		return err
	}
	return b.WriteReflections(dir, script, rig.Reflections, q)
}

// writeLightmap finishes the lightmap and writes its files, each where in
// places it.
func (b *Baker) writeLightmap(in func(name string) string, script *Script) error {
	// Write the light and its direction.
	began := time.Now()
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

	// Leave the rest white.
	for _, name := range []string{script.Shadows, script.Charts} {
		if name == "" {
			continue
		}
		if err := writeWhite(in(name), script.Size, script.Size); err != nil {
			return err
		}
	}
	b.step("wrote", began, "%d by %d", script.Size, script.Size)
	return nil
}

// writeVolumes lights the light probe volumes and writes their files, each
// where in places it.
func (b *Baker) writeVolumes(in func(name string) string, volumes []scriptVolume, q Quality) error {
	// Light and write each volume, counting the probes.
	began := time.Now()
	total := 0
	for _, v := range volumes {
		// The haze reads a coarser volume.
		lit := v.Volume
		if v.Fog != "" {
			lit = lit.coarser(fogStep)
		}
		probes, err := b.Probes(lit, q)
		if err != nil {
			return err
		}
		total += lit.Cells[0] * lit.Cells[1] * lit.Cells[2]

		// Write what the volume is for.
		if v.Fog != "" {
			if err := WriteFog(in(v.Fog), v.Volume, lit, probes); err != nil {
				return err
			}
			continue
		}
		if err := WriteVolume(in(v.Light), v.Volume, probes); err != nil {
			return err
		}
		if v.Shadows != "" {
			if err := writeWhite(in(v.Shadows), v.Cells[0]*v.Cells[2], v.Cells[1]); err != nil {
				return err
			}
		}
	}
	b.step("probes", began, "%d in %d volumes", total, len(volumes))
	return nil
}
