package studio

import (
	"cmp"
	"encoding/binary"
	"math"
	"math/bits"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/klauspost/compress/zstd"
	"github.com/paralin/modlock/source2/kv3"
	"github.com/paralin/modlock/source2/physics"
	"github.com/paralin/modlock/source2/resource"
	"github.com/pkg/errors"
)

// recentModel is one model's meshes, kept for its buffer requests.
type recentModel struct {
	name   string
	meshes []mesh
}

// recentModels is how many models Assets keeps meshes for: more than the
// page loads at once.
const recentModels = 16

// model answers a model's meshes, mesh groups, levels of detail and the
// texture parameters of every material its draw calls name. The page
// fetches each buffer by position.
func (a *Assets) model(w http.ResponseWriter, r *http.Request) {
	// Read the model's meshes and keep them for its buffer requests.
	name := r.PathValue("name")
	blocks, err := a.read(name)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	found, err := meshes(blocks)
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	a.remember(name, found)

	// Describe the meshes and count the levels of detail.
	data, _ := decodeTag(blocks, "DATA")
	out := &Model{
		DefaultGroups: uint64(kv3.Number(data["m_nDefaultMeshGroupMask"])),
		Lods:          1,
		Materials:     map[string]*Material{},
	}
	for _, group := range kv3.List(data["m_meshGroups"]) {
		group, _ := group.(string)
		out.Groups = append(out.Groups, group)
	}
	for _, m := range found {
		out.Meshes = append(out.Meshes, m.desc)
		out.Lods = max(out.Lods, uint32(bits.Len64(m.desc.LodMask)))
	}
	out.Collision = collision(blocks)

	// Read each material the draw calls name once.
	for _, m := range found {
		for _, call := range m.desc.DrawCalls {
			if _, seen := out.Materials[call.Material]; call.Material != "" && !seen {
				out.Materials[call.Material] = a.material(call.Material)
			}
		}
	}
	writeMessage(w, out)
}

// buffer answers one mesh buffer's bytes, meshopt-encoded when the model
// says so; the page decodes them. The mesh is its position in the Model and
// kind is "vertex" or "index".
func (a *Assets) buffer(w http.ResponseWriter, r *http.Request) {
	// Find the buffer by position.
	found, err := a.modelMeshes(r.PathValue("name"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	m, _ := strconv.Atoi(r.PathValue("mesh"))
	i, _ := strconv.Atoi(r.PathValue("index"))
	if m < 0 || m >= len(found) {
		http.Error(w, "no such mesh", http.StatusNotFound)
		return
	}
	buffers := found[m].vertex
	if r.PathValue("kind") == "index" {
		buffers = found[m].index
	}
	if i < 0 || i >= len(buffers) {
		http.Error(w, "no such buffer", http.StatusNotFound)
		return
	}

	// Remove its zstd layer; meshopt stays for the page.
	data := buffers[i].data
	if buffers[i].zstd {
		if data, err = unzstd(data); err != nil {
			http.Error(w, err.Error(), http.StatusUnprocessableEntity)
			return
		}
	}
	writeBytes(w, "application/octet-stream", data)
}

// modelMeshes returns a model's meshes, reading the model only when it is
// not one of those read last.
func (a *Assets) modelMeshes(name string) ([]mesh, error) {
	// Answer a buffer request from the models read last.
	a.mu.Lock()
	for _, model := range a.recent {
		if model.name == name {
			a.mu.Unlock()
			return model.meshes, nil
		}
	}
	a.mu.Unlock()

	// Read the model and keep it for its other buffer requests.
	blocks, err := a.read(name)
	if err != nil {
		return nil, err
	}
	found, err := meshes(blocks)
	if err != nil {
		return nil, err
	}
	a.remember(name, found)
	return found, nil
}

// remember keeps a model's meshes as the newest of those read last,
// forgetting the oldest beyond recentModels.
func (a *Assets) remember(name string, found []mesh) {
	// Another request may have read the model meanwhile, so drop its copy.
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recent = slices.DeleteFunc(a.recent, func(m recentModel) bool { return m.name == name })
	a.recent = slices.Insert(a.recent, 0, recentModel{name, found})
	a.recent = a.recent[:min(len(a.recent), recentModels)]
}

// mesh is one mesh of a model as the page sees it, with each buffer's
// stored bytes beside its description.
type mesh struct {
	desc          *Mesh
	vertex, index []storedBuffer
}

// storedBuffer is a buffer's stored bytes, zstd still applied when zstd is
// set.
type storedBuffer struct {
	data []byte
	zstd bool
}

// meshes reads every mesh of a model, in every level of detail and mesh
// group, with the masks that select them. A mesh it cannot read is left out,
// and a model with only collision has none.
func meshes(blocks []resource.Block) ([]mesh, error) {
	// Read the list of meshes.
	ctrl, err := decodeTag(blocks, "CTRL")
	if err != nil {
		if !slices.ContainsFunc(blocks, func(b resource.Block) bool { return b.Tag == "CTRL" }) {
			return nil, nil
		}
		return nil, err
	}

	// Read each mesh. DATA holds their level of detail and mesh group masks,
	// by mesh index.
	data, _ := decodeTag(blocks, "DATA")
	lods, groups := kv3.List(data["m_refLODGroupMasks"]), kv3.List(data["m_refMeshGroupMasks"])
	var out []mesh
	for _, item := range kv3.List(ctrl["embedded_meshes"]) {
		// Read its buffers.
		desc, _ := item.(map[string]any)
		if desc == nil {
			continue
		}
		m, dataBlock, meshIndex, ok := readMesh(blocks, desc)
		if !ok {
			continue
		}

		// Without masks, it draws at the finest level in every group.
		m.desc.LodMask, m.desc.GroupMask = 1, ^uint64(0)
		if meshIndex < len(lods) {
			m.desc.LodMask = uint64(kv3.Number(lods[meshIndex]))
		}
		if meshIndex < len(groups) {
			m.desc.GroupMask = uint64(kv3.Number(groups[meshIndex]))
		}

		// Read its draw calls.
		mdat, err := decodeBlock(blocks, dataBlock)
		if err != nil {
			continue
		}
		m.desc.DrawCalls = drawCalls(mdat)
		out = append(out, m)
	}
	return out, nil
}

// readMesh reads one embedded mesh's buffers in either of the two layouts
// compiled models use: its own block per buffer, described in CTRL, or every
// buffer of the mesh packed in one MBUF block. It returns the mesh, the
// block of its draw data and its index in DATA's masks.
func readMesh(blocks []resource.Block, desc map[string]any) (mesh, int, int, bool) {
	// MBUF layout: snake_case names and one block of buffers.
	if desc["vbib_block"] != nil {
		name, _ := desc["name"].(string)
		m := mesh{desc: &Mesh{Name: name}}
		index := int(kv3.Number(desc["vbib_block"]))
		if index < 0 || index >= len(blocks) || desc["data_block"] == nil {
			return mesh{}, 0, 0, false
		}
		if err := readVBIB(blocks[index].Data, &m); err != nil {
			return mesh{}, 0, 0, false
		}
		return m, int(kv3.Number(desc["data_block"])), int(kv3.Number(desc["mesh_index"])), true
	}

	// KV3 layout: each buffer in its own block.
	if desc["m_nDataBlock"] == nil {
		return mesh{}, 0, 0, false
	}
	name, _ := desc["m_Name"].(string)
	m := mesh{desc: &Mesh{Name: name}}
	m.desc.VertexBuffers, m.vertex = kv3Buffers(blocks, desc["m_vertexBuffers"])
	m.desc.IndexBuffers, m.index = kv3Buffers(blocks, desc["m_indexBuffers"])
	return m, int(kv3.Number(desc["m_nDataBlock"])), int(kv3.Number(desc["m_nMeshIndex"])), true
}

// drawCalls reads every draw call of a mesh's scene objects from its MDAT
// block.
func drawCalls(mdat map[string]any) []*DrawCall {
	var out []*DrawCall
	for _, object := range kv3.List(mdat["m_sceneObjects"]) {
		calls, _ := object.(map[string]any)
		for _, item := range kv3.List(calls["m_drawCalls"]) {
			call, _ := item.(map[string]any)
			material, _ := call["m_material"].(string)
			var vertex []uint32
			for _, b := range kv3.List(call["m_vertexBuffers"]) {
				buffer, _ := b.(map[string]any)
				vertex = append(vertex, uint32(kv3.Number(buffer["m_hBuffer"])))
			}
			index, _ := call["m_indexBuffer"].(map[string]any)
			out = append(out, &DrawCall{
				Material:      material,
				VertexBuffers: vertex,
				IndexBuffer:   uint32(kv3.Number(index["m_hBuffer"])),
				StartIndex:    uint32(kv3.Number(call["m_nStartIndex"])),
				IndexCount:    uint32(kv3.Number(call["m_nIndexCount"])),
				BaseVertex:    int32(kv3.Number(call["m_nBaseVertex"])),
				Tint:          callTint(call),
			})
		}
	}
	return out
}

// callTint reads a draw call's linear tint and opacity, or nil for white and
// opaque.
func callTint(call map[string]any) []float32 {
	// Start from white and opaque, which a call without either is.
	tint := []float32{1, 1, 1, 1}
	if color := kv3.List(call["m_vTintColor"]); len(color) >= 3 {
		for i := range 3 {
			tint[i] = float32(kv3.Number(color[i]))
		}
	}
	if alpha, ok := call["m_flAlpha"]; ok {
		tint[3] = float32(kv3.Number(alpha))
	}
	if slices.Equal(tint, []float32{1, 1, 1, 1}) {
		return nil
	}
	return tint
}

// kv3Buffers reads buffers that CTRL describes, each in its own block.
func kv3Buffers(blocks []resource.Block, value any) ([]*Buffer, []storedBuffer) {
	var descs []*Buffer
	var stored []storedBuffer
	for _, item := range kv3.List(value) {
		// Describe the buffer and find its block.
		desc, _ := item.(map[string]any)
		buffer := &Buffer{
			Count:   uint32(kv3.Number(desc["m_nElementCount"])),
			Stride:  uint32(kv3.Number(desc["m_nElementSizeInBytes"])),
			Meshopt: desc["m_bMeshoptCompressed"] == true,
		}
		s := storedBuffer{zstd: desc["m_bCompressedZSTD"] == true}
		if index := int(kv3.Number(desc["m_nBlockIndex"])); index >= 0 && index < len(blocks) {
			s.data = blocks[index].Data
		}

		// Read its vertex attributes.
		for _, f := range kv3.List(desc["m_inputLayoutFields"]) {
			field, _ := f.(map[string]any)
			semantic, _ := field["m_pSemanticName"].(string)
			buffer.Fields = append(buffer.Fields, &Field{
				Semantic: strings.ToUpper(semantic),
				Index:    uint32(kv3.Number(field["m_nSemanticIndex"])),
				Format:   uint32(kv3.Number(field["m_Format"])),
				Offset:   uint32(kv3.Number(field["m_nOffset"])),
			})
		}
		descs, stored = append(descs, buffer), append(stored, s)
	}
	return descs, stored
}

// readVBIB reads an MBUF block into m: a header of two (offset, count)
// tables, one of vertex and one of index buffers, each entry 24 bytes with
// offsets relative to the field that holds them.
func readVBIB(b []byte, m *mesh) error {
	// Read numbers and tables, neither of which may pass the end.
	u32 := func(at int) (int, error) {
		if at < 0 || at+4 > len(b) {
			return 0, errors.New("the buffer block is truncated")
		}
		return int(binary.LittleEndian.Uint32(b[at:])), nil
	}
	table := func(at int) ([]*Buffer, []storedBuffer, error) {
		// Read the table's place and length.
		offset, err := u32(at)
		if err != nil {
			return nil, nil, err
		}
		count, err := u32(at + 4)
		if err != nil {
			return nil, nil, err
		}

		// Read each entry: count, size and flags, fields and data.
		var descs []*Buffer
		var stored []storedBuffer
		for i, entry := 0, at+offset; i < count; i, entry = i+1, entry+24 {
			var v [6]int
			for j := range v {
				if v[j], err = u32(entry + 4*j); err != nil {
					return nil, nil, err
				}
			}
			buffer, s, err := vbibEntry(b, entry, v)
			if err != nil {
				return nil, nil, err
			}
			descs, stored = append(descs, buffer), append(stored, s)
		}
		return descs, stored, nil
	}

	// Read the header's two tables.
	var err error
	if m.desc.VertexBuffers, m.vertex, err = table(0); err != nil {
		return err
	}
	m.desc.IndexBuffers, m.index, err = table(8)
	return err
}

// vbibEntry reads one MBUF buffer entry at entry, whose six words are v:
// count, size with flags, field offset, field count, data offset and data
// size.
func vbibEntry(b []byte, entry int, v [6]int) (*Buffer, storedBuffer, error) {
	// The size word carries the stride and the compression flags.
	size := v[1]
	buffer := &Buffer{
		Count:   uint32(v[0]),
		Stride:  uint32(size & 0x3ffffff),
		Meshopt: size&0x4000000 == 0,
	}
	s := storedBuffer{zstd: size&0x8000000 != 0}

	// Each field is 56 bytes: a 32 byte name, then index, format and offset.
	fields := entry + 8 + v[2]
	for f := 0; f < v[3]; f++ {
		at := fields + 56*f
		if at < 0 || at+56 > len(b) {
			return nil, s, errors.New("the buffer block is truncated")
		}
		name, _, _ := strings.Cut(string(b[at:at+32]), "\x00")
		buffer.Fields = append(buffer.Fields, &Field{
			Semantic: strings.ToUpper(name),
			Index:    binary.LittleEndian.Uint32(b[at+32:]),
			Format:   binary.LittleEndian.Uint32(b[at+36:]),
			Offset:   binary.LittleEndian.Uint32(b[at+40:]),
		})
	}

	// Stored at full size, a buffer is neither meshopt nor zstd encoded.
	start := entry + 16 + v[4]
	if start < 0 || start+v[5] > len(b) {
		return nil, s, errors.New("the buffer block is truncated")
	}
	s.data = b[start : start+v[5]]
	if len(s.data) >= int(buffer.Count)*int(buffer.Stride) {
		buffer.Meshopt, s.zstd = false, false
	}
	return buffer, s, nil
}

// unzstd removes a buffer's zstd layer.
func unzstd(data []byte) ([]byte, error) {
	decoder, err := zstd.NewReader(nil)
	if err != nil {
		return nil, err
	}
	defer decoder.Close()
	return decoder.DecodeAll(data, nil)
}

// collision draws every collision shape of a model's PHYS block, compounds
// included, as one triangle mesh, or returns nil for a model without one.
func collision(blocks []resource.Block) *Collision {
	// Read the block.
	phys, err := physics.Read(blocks)
	if err != nil {
		return nil
	}

	// Lay the shapes' triangles end to end.
	out := &Collision{}
	var vertices uint32
	out.Shapes = uint32(phys.Shapes(func(shape physics.Shape) {
		for _, p := range shape.Points {
			for _, c := range p {
				out.Positions = binary.LittleEndian.AppendUint32(out.Positions, math.Float32bits(float32(c)))
			}
		}
		for _, t := range shape.Triangles {
			for _, i := range t {
				out.Indices = binary.LittleEndian.AppendUint32(out.Indices, vertices+i)
			}
		}
		vertices += uint32(len(shape.Points))
	}))
	if out.Shapes == 0 {
		return nil
	}
	return out
}

// skin returns the materials a model's draw calls take in the named material
// group, by the call's index across the model's meshes, or nothing for the
// default group and for a group the model does not have.
func (a *Assets) skin(model, skin string) map[uint32]string {
	// Read the groups; the first is the one the draw calls name.
	if skin == "" || skin == "default" || skin == "0" {
		return nil
	}
	blocks, err := a.read(model)
	if err != nil {
		return nil
	}
	data, err := decodeTag(blocks, "DATA")
	if err != nil {
		return nil
	}
	groups := kv3.List(data["m_materialGroups"])
	at := slices.IndexFunc(groups, func(item any) bool {
		group, _ := item.(map[string]any)
		name, _ := group["m_name"].(string)
		return strings.EqualFold(cmp.Or(name, "default"), skin)
	})
	if at < 1 {
		return nil
	}

	// Map each default material to the one that takes its place.
	base, _ := groups[0].(map[string]any)
	worn, _ := groups[at].(map[string]any)
	from, to := kv3.List(base["m_materials"]), kv3.List(worn["m_materials"])
	swaps := map[string]string{}
	for i := range min(len(from), len(to)) {
		drawn, _ := from[i].(string)
		if material, _ := to[i].(string); drawn != "" && material != "" && material != drawn {
			swaps[drawn] = material
		}
	}

	// Name the swapped material of each draw call.
	found, err := meshes(blocks)
	if err != nil {
		return nil
	}
	out := map[uint32]string{}
	call := uint32(0)
	for _, m := range found {
		for _, draw := range m.desc.DrawCalls {
			if material, ok := swaps[draw.Material]; ok {
				out[call] = material
			}
			call++
		}
	}
	return out
}
