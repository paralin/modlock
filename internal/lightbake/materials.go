package lightbake

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/paralin/modlock/source2/kv3"
	"github.com/paralin/modlock/source2/resource"
	"github.com/paralin/modlock/source2/texture"
	"github.com/paralin/modlock/source2/vpk"
	"github.com/pkg/errors"
)

// Material is what a surface does to light.
type Material struct {
	// Albedo is the share of the light it sends back, by linear color.
	Albedo vec3 `json:"albedo"`
	// Emission is the light it gives off by itself.
	Emission vec3 `json:"emission"`
	// Transparent lets light through as if the surface were not there.
	Transparent bool `json:"transparent,omitempty"`
}

// Materials finds what each material, named by its path, does to light.
type Materials interface {
	Material(name string) *Material
}

// Table is materials by name; one it lacks is a middle gray.
type Table map[string]*Material

// gray is a material nothing is known about.
var gray = &Material{Albedo: vec3{0.4, 0.4, 0.4}}

// Material returns the material named.
func (t Table) Material(name string) *Material {
	if m, ok := t[name]; ok {
		return m
	}
	return gray
}

// ReadTable reads materials from a JSON file.
func ReadTable(path string) (Table, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	t := Table{}
	return t, json.Unmarshal(data, &t)
}

// GameMaterials reads materials the way the game finds them: compiled files
// in its folders first, then its archives.
type GameMaterials struct {
	dirs     []string
	archives []*vpk.Archive
	known    Table
}

// OpenGameMaterials reads from each path: a folder of compiled files with any
// pak01 archive in it, or an archive. A path that is missing is left out.
func OpenGameMaterials(paths ...string) (*GameMaterials, error) {
	g := &GameMaterials{known: Table{}}
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		if info.IsDir() {
			g.dirs = append(g.dirs, path)
			path = filepath.Join(path, "pak01_dir.vpk")
		}
		archive, err := vpk.OpenArchive(path)
		if err != nil {
			if os.IsNotExist(errors.Cause(err)) {
				continue
			}
			return nil, err
		}
		g.archives = append(g.archives, archive)
	}
	return g, nil
}

// read returns a compiled file.
func (g *GameMaterials) read(name string) ([]byte, error) {
	for _, dir := range g.dirs {
		if data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name))); err == nil {
			return data, nil
		}
	}
	for _, archive := range g.archives {
		if data, err := archive.ReadFile(name); err == nil {
			return data, nil
		}
	}
	return nil, errors.Errorf("no %s", name)
}

// Known returns every material asked for so far.
func (g *GameMaterials) Known() Table { return g.known }

// Material returns the material named, or a gray one when it cannot be read.
func (g *GameMaterials) Material(name string) *Material {
	if m, ok := g.known[name]; ok {
		return m
	}
	m, err := g.load(name)
	if err != nil {
		m = gray
	}
	g.known[name] = m
	return m
}

// parameters are a compiled material's settings by name.
type parameters struct {
	textures map[string]string
	numbers  map[string]float32
	vectors  map[string][]float32
}

// number returns a setting, by the name or the name of its first layer.
func (p *parameters) number(name string, fallback float32) float32 {
	for _, n := range []string{name, name + "1"} {
		if v, ok := p.numbers[n]; ok {
			return v
		}
	}
	return fallback
}

// vector returns a color setting, by the name or the name of its first layer.
func (p *parameters) vector(name string) vec3 {
	for _, n := range []string{name, name + "1"} {
		if v := p.vectors[n]; len(v) >= 3 {
			return vec3(v[:3])
		}
	}
	return vec3{1, 1, 1}
}

// load reads a material and averages what its textures do to light.
func (g *GameMaterials) load(name string) (*Material, error) {
	// Read its settings.
	data, err := g.read(name + "_c")
	if err != nil {
		return nil, err
	}
	block, err := resource.ReadBlock(data, "DATA")
	if err != nil {
		return nil, err
	}
	decoded, err := kv3.Decode(block)
	if err != nil {
		return nil, err
	}
	root, _ := decoded.(map[string]any)
	p := &parameters{textures: map[string]string{}, numbers: map[string]float32{}, vectors: map[string][]float32{}}
	each := func(field string, set func(name string, item map[string]any)) {
		for _, one := range kv3.List(root[field]) {
			item, _ := one.(map[string]any)
			key, _ := item["m_name"].(string)
			set(key, item)
		}
	}
	each("m_textureParams", func(key string, item map[string]any) { p.textures[key], _ = item["m_pValue"].(string) })
	each("m_intParams", func(key string, item map[string]any) { p.numbers[key] = float32(kv3.Number(item["m_nValue"])) })
	each("m_floatParams", func(key string, item map[string]any) { p.numbers[key] = float32(kv3.Number(item["m_flValue"])) })
	each("m_vectorParams", func(key string, item map[string]any) { p.vectors[key] = floats(item["m_value"]) })

	// See through a surface that blends with what is behind it.
	m := &Material{}
	shader, _ := root["m_shaderName"].(string)
	if p.numbers["F_TRANSLUCENT"] != 0 || strings.Contains(shader, "overlay") || strings.Contains(shader, "glass") {
		m.Transparent = true
		return m, nil
	}

	// Average its color, tinted.
	color := vec3{0.4, 0.4, 0.4}
	if average, ok := g.average(p, "g_tColor"); ok {
		color = average
	}
	tint := p.vector("g_vColorTint")
	levels := p.vector("g_vAlbedoContrastSaturationBrightness")
	for c := range color {
		m.Albedo[c] = min(color[c]*linear(tint[c])*levels[2], 0.9)
	}

	// Add its glow.
	glow, tinted := float32(0), vec3{1, 1, 1}
	if p.numbers["F_SELF_ILLUM"] != 0 {
		glow, tinted = p.number("g_flSelfIllumScale", 1), p.vector("g_vSelfIllumTint")
		if mask, ok := g.average(p, "g_tSelfIllumMask"); ok {
			glow *= mask[0]
		}
	} else if scale, ok := p.numbers["g_fLayerSelfIllumScale1"]; ok {
		if packed, ok := g.average(p, "g_tPacked"); ok {
			glow, tinted = scale*packed[0], p.vector("g_vLayerSelfIllumTint")
		}
	}
	for c := range color {
		m.Emission[c] = glow * linear(tinted[c]) * m.Albedo[c]
	}
	return m, nil
}

// average returns the mean linear color of the texture a setting names, by
// the name or the name of its first layer.
func (g *GameMaterials) average(p *parameters, setting string) (vec3, bool) {
	name := p.textures[setting]
	if name == "" {
		name = p.textures[setting+"1"]
	}
	if name == "" {
		return vec3{}, false
	}
	data, err := g.read(name + "_c")
	if err != nil {
		return vec3{}, false
	}
	t, err := texture.Read(data)
	if err != nil {
		return vec3{}, false
	}
	return vec3(t.Reflectivity()), true
}

// linear converts an sRGB component to linear light.
func linear(c float32) float32 { return pow(max(c, 0), 2.2) }

func pow(a, b float32) float32 { return float32(math.Pow(float64(a), float64(b))) }
