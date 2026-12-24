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
	// Size is the lightmap's width.
	Size int
	// Tile is the width of the tiles its texel file is stored in.
	Tile int
	// Seams is the file of the edges two charts share.
	Seams string
	// Light is the file to write the lightmap's light to.
	Light string
	// Toward is the file to write the light's direction to.
	Toward string
	// Shadows is the file to write the lights' shadows to.
	Shadows string
	// Charts is the debugging image of the charts.
	Charts string
	// Map is the map's name, as its folder under maps has it.
	Map string
	// Volumes are the light probe volumes, in the order the script has them.
	Volumes []ScriptVolume
}

// scriptCommands are the script's commands that take numbers or describe the
// volume the last lpv_cells began.
var scriptCommands = map[string]struct {
	numbers  int
	inVolume bool
}{
	"lightmap_image_gpu":                   {numbers: 3},
	"lpv_cells":                            {numbers: 3},
	"lpv_box":                              {numbers: 6, inVolume: true},
	"lpv_local_to_world":                   {numbers: 12, inVolume: true},
	"lpv_image_write_ambientcube":          {inVolume: true},
	"lpv_image_write_direct_light_shadows": {inVolume: true},
	"lpv_image_write_fog":                  {inVolume: true},
}

// ReadScript reads the commands of a lighting script.
func ReadScript(path string) (*Script, error) {
	// Read the file.
	text, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	// Run each line, naming it in any error.
	s := &Script{}
	for i, line := range strings.Split(string(text), "\n") {
		if err := s.read(line); err != nil {
			return nil, errors.Wrapf(err, "%s line %d", filepath.Base(path), i+1)
		}
	}
	return s, nil
}

// read adds one line of a script.
func (s *Script) read(line string) error {
	// Take the map's name from the comment that holds its path.
	if comment, ok := strings.CutPrefix(line, "//"); ok {
		name, isMap := strings.CutSuffix(filepath.ToSlash(strings.TrimSpace(comment)), ".vmap")
		if s.Map == "" && isMap {
			s.Map = strings.TrimPrefix(name, "maps/")
		}
		return nil
	}

	// Split the command from its arguments.
	fields := strings.Fields(line)
	if len(fields) == 0 || strings.HasPrefix(fields[0], "//") {
		return nil
	}
	command, argument := fields[0], ""
	if len(fields) > 1 {
		argument = fields[1]
	}
	var numbers []float32
	for _, field := range fields[1:] {
		n, err := strconv.ParseFloat(field, 32)
		if err != nil {
			break
		}
		numbers = append(numbers, float32(n))
	}

	// Refuse one that lacks what it needs.
	needs := scriptCommands[command]
	if needs.inVolume && len(s.Volumes) == 0 {
		return errors.Errorf("%s comes before lpv_cells", command)
	}
	if len(numbers) < needs.numbers {
		return errors.Errorf("%s needs %d numbers", command, needs.numbers)
	}
	volume := &ScriptVolume{}
	if needs.inVolume {
		volume = &s.Volumes[len(s.Volumes)-1]
	}

	// Keep what shapes the output; how the tool gets there is its own.
	switch command {
	case "lightmap_image_gpu":
		s.Size, s.Tile = int(numbers[0]), int(numbers[2])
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
		volume.Cells = [3]int{int(numbers[0]), int(numbers[1]), int(numbers[2])}
		s.Volumes = append(s.Volumes, *volume)
	case "lpv_box":
		volume.Low, volume.High = vec3(numbers[:3]), vec3(numbers[3:6])
	case "lpv_local_to_world":
		volume.Place = numbers[:12]
	case "lpv_image_write_ambientcube":
		volume.Light = argument // the last write is the finished one
		volume.Number = cubeNumber(argument)
	case "lpv_image_write_direct_light_shadows":
		volume.Shadows = argument
	case "lpv_image_write_fog":
		volume.Fog = argument
	}
	return nil
}

// Open loads the scene beside a script, adds a rig's lights and lights it.
func Open(device *vulkan.Device, dir string, script *Script, materials Materials, rig *Rig, q Quality, log io.Writer) (*Baker, error) {
	// Read the scene.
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
		// Light the volume, more coarsely when it is the haze's.
		lit := v.Volume
		if v.Fog != "" {
			lit = lit.coarser(fogStep)
		}
		probes, err := b.Probes(lit, q)
		if err != nil {
			return err
		}
		total += lit.probes()

		// Write its files.
		if v.Fog != "" {
			err = WriteFog(in(v.Fog), v.Volume, lit, probes)
		} else {
			err = WriteVolume(in(v.Light), lit, probes)
			if err == nil && v.Shadows != "" {
				err = writeWhite(in(v.Shadows), v.Cells[0]*v.Cells[2], v.Cells[1])
			}
		}
		if err != nil {
			return err
		}
	}
	b.step("probes", began, "%d in %d volumes", total, len(script.Volumes))

	// Draw what the map's metal and polish reflect.
	return b.WriteReflections(dir, script, rig.Reflections, q)
}
