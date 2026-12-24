package studio

import "github.com/paralin/modlock/source2/kv3"

// material returns a material's shader and parameters, or an empty material
// when it cannot be read.
func (a *Assets) material(name string) *Material {
	// Read the material's data.
	out := &Material{
		Textures: map[string]string{},
		Ints:     map[string]int64{},
		Floats:   map[string]float32{},
		Vectors:  map[string]*Vector{},
	}
	data, _, err := a.readData(name + "_c")
	if err != nil {
		return out
	}
	out.Shader = data.text("m_shaderName")

	// Read its textures, features and numbers.
	params := func(key string, set func(name string, param fields)) {
		for _, param := range data.objects(key) {
			if name := param.text("m_name"); name != "" {
				set(name, param)
			}
		}
	}
	params("m_textureParams", func(name string, param fields) {
		if value := param.text("m_pValue"); value != "" {
			out.Textures[name] = value + "_c"
		}
	})
	params("m_intParams", func(name string, param fields) { out.Ints[name] = int64(param.number("m_nValue")) })
	params("m_floatParams", func(name string, param fields) { out.Floats[name] = float32(param.number("m_flValue")) })
	params("m_vectorParams", func(name string, param fields) {
		var v [4]float32
		for i, item := range param.list("m_value") {
			if i < len(v) {
				v[i] = float32(kv3.Number(item))
			}
		}
		out.Vectors[name] = &Vector{X: v[0], Y: v[1], Z: v[2], W: v[3]}
	})
	return out
}
