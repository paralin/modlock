package studio

import (
	"encoding/binary"
	"math/bits"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/klauspost/compress/zstd"
	"github.com/paralin/modlock/source2/kv3"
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
	if _, ok := resource.Find(blocks, "CTRL"); !ok {
		return nil, nil
	}
	ctrl, err := decodeTag(blocks, "CTRL")
	if err != nil {
		return nil, err
	}

	// DATA holds each mesh's level of detail and mesh group masks, by mesh
	// index. A mesh without them draws at the finest level in every group.
	data, _ := decodeTag(blocks, "DATA")
	mask := func(key string, index int, otherwise uint64) uint64 {
		if masks := data.list(key); index >= 0 && index < len(masks) {
			return uint64(kv3.Number(masks[index]))
		}
		return otherwise
	}

	// Read each mesh whose buffers and draw data are whole.
	var out []mesh
	for _, desc := range ctrl.objects("embedded_meshes") {
		m, dataBlock, index, ok := readMesh(blocks, desc)
		if !ok {
			continue
		}
		mdat, err := decodeBlock(blocks, dataBlock)
		if err != nil {
			continue
		}
		m.desc.LodMask = mask("m_refLODGroupMasks", index, 1)
		m.desc.GroupMask = mask("m_refMeshGroupMasks", index, ^uint64(0))
		m.desc.DrawCalls = drawCalls(mdat)
		out = append(out, m)
	}
	return out, nil
}

// readMesh reads one embedded mesh's buffers in either of the two layouts
// compiled models use: its own block per buffer, described in CTRL, or every
// buffer of the mesh packed in one MBUF block. It returns the mesh, the
// block of its draw data and its index in DATA's masks.
func readMesh(blocks []resource.Block, desc fields) (m mesh, dataBlock, index int, ok bool) {
	// MBUF layout: snake_case names and one block of buffers.
	if desc["vbib_block"] != nil {
		m.desc = &Mesh{Name: desc.text("name")}
		at := int(desc.number("vbib_block"))
		ok = at >= 0 && at < len(blocks) && desc["data_block"] != nil && readVBIB(blocks[at].Data, &m) == nil
		return m, int(desc.number("data_block")), int(desc.number("mesh_index")), ok
	}

	// KV3 layout: each buffer in its own block.
	m.desc = &Mesh{Name: desc.text("m_Name")}
	m.desc.VertexBuffers, m.vertex = kv3Buffers(blocks, desc.objects("m_vertexBuffers"))
	m.desc.IndexBuffers, m.index = kv3Buffers(blocks, desc.objects("m_indexBuffers"))
	return m, int(desc.number("m_nDataBlock")), int(desc.number("m_nMeshIndex")), desc["m_nDataBlock"] != nil
}

// drawCalls reads every draw call of a mesh's scene objects from its MDAT
// block.
func drawCalls(mdat fields) []*DrawCall {
	var out []*DrawCall
	for _, object := range mdat.objects("m_sceneObjects") {
		for _, call := range object.objects("m_drawCalls") {
			var vertex []uint32
			for _, buffer := range call.objects("m_vertexBuffers") {
				vertex = append(vertex, uint32(buffer.number("m_hBuffer")))
			}
			out = append(out, &DrawCall{
				Material:      call.text("m_material"),
				VertexBuffers: vertex,
				IndexBuffer:   uint32(call.object("m_indexBuffer").number("m_hBuffer")),
				StartIndex:    uint32(call.number("m_nStartIndex")),
				IndexCount:    uint32(call.number("m_nIndexCount")),
				BaseVertex:    int32(call.number("m_nBaseVertex")),
				Tint:          callTint(call),
			})
		}
	}
	return out
}

// callTint reads a draw call's linear tint and opacity, or nil for white and
// opaque.
func callTint(call fields) []float32 {
	// Read the color and opacity the call has.
	tint := []float32{1, 1, 1, 1}
	if color := call.list("m_vTintColor"); len(color) >= 3 {
		for i := range 3 {
			tint[i] = float32(kv3.Number(color[i]))
		}
	}
	if _, ok := call["m_flAlpha"]; ok {
		tint[3] = float32(call.number("m_flAlpha"))
	}

	// A plain call needs none.
	if slices.Equal(tint, []float32{1, 1, 1, 1}) {
		return nil
	}
	return tint
}

// kv3Buffers reads the buffers descs describe, each in its own block.
func kv3Buffers(blocks []resource.Block, descs []fields) ([]*Buffer, []storedBuffer) {
	var buffers []*Buffer
	var stored []storedBuffer
	for _, desc := range descs {
		// Describe the buffer and find its block.
		buffer := &Buffer{
			Count:   uint32(desc.number("m_nElementCount")),
			Stride:  uint32(desc.number("m_nElementSizeInBytes")),
			Meshopt: desc.is("m_bMeshoptCompressed"),
		}
		s := storedBuffer{zstd: desc.is("m_bCompressedZSTD")}
		if index := int(desc.number("m_nBlockIndex")); index >= 0 && index < len(blocks) {
			s.data = blocks[index].Data
		}

		// Read its vertex attributes.
		for _, field := range desc.objects("m_inputLayoutFields") {
			buffer.Fields = append(buffer.Fields, &Field{
				Semantic: strings.ToUpper(field.text("m_pSemanticName")),
				Index:    uint32(field.number("m_nSemanticIndex")),
				Format:   uint32(field.number("m_Format")),
				Offset:   uint32(field.number("m_nOffset")),
			})
		}
		buffers, stored = append(buffers, buffer), append(stored, s)
	}
	return buffers, stored
}

// errTruncated reports an MBUF block that ends inside what it describes.
var errTruncated = errors.New("the buffer block is truncated")

// words reads count little-endian 32-bit words of b at at.
func words(b []byte, at, count int) ([]int, error) {
	if at < 0 || at+4*count > len(b) {
		return nil, errTruncated
	}
	out := make([]int, count)
	for i := range out {
		out[i] = int(binary.LittleEndian.Uint32(b[at+4*i:]))
	}
	return out, nil
}

// readVBIB reads an MBUF block into m: a header of two (offset, count)
// tables, one of vertex and one of index buffers, each entry 24 bytes with
// offsets relative to the field that holds them.
func readVBIB(b []byte, m *mesh) (err error) {
	if m.desc.VertexBuffers, m.vertex, err = vbibTable(b, 0); err != nil {
		return err
	}
	m.desc.IndexBuffers, m.index, err = vbibTable(b, 8)
	return err
}

// vbibTable reads the buffers of the MBUF table whose offset and count are at
// at.
func vbibTable(b []byte, at int) ([]*Buffer, []storedBuffer, error) {
	// Read the table's place and length.
	head, err := words(b, at, 2)
	if err != nil {
		return nil, nil, err
	}

	// Read each entry.
	var buffers []*Buffer
	var stored []storedBuffer
	for i := range head[1] {
		buffer, s, err := vbibEntry(b, at+head[0]+24*i)
		if err != nil {
			return nil, nil, err
		}
		buffers, stored = append(buffers, buffer), append(stored, s)
	}
	return buffers, stored, nil
}

// vbibEntry reads the MBUF buffer entry at entry, six words: count, size with
// flags, field offset, field count, data offset and data size.
func vbibEntry(b []byte, entry int) (*Buffer, storedBuffer, error) {
	// The size word carries the stride and the compression flags.
	v, err := words(b, entry, 6)
	if err != nil {
		return nil, storedBuffer{}, err
	}
	size := v[1]
	buffer := &Buffer{Count: uint32(v[0]), Stride: uint32(size & 0x3ffffff), Meshopt: size&0x4000000 == 0}
	s := storedBuffer{zstd: size&0x8000000 != 0}

	// Each field is 56 bytes: a 32 byte name, then index, format and offset.
	for f := range v[3] {
		at := entry + 8 + v[2] + 56*f
		field, err := words(b, at, 14)
		if err != nil {
			return nil, s, err
		}
		name, _, _ := strings.Cut(string(b[at:at+32]), "\x00")
		buffer.Fields = append(buffer.Fields, &Field{
			Semantic: strings.ToUpper(name),
			Index:    uint32(field[8]),
			Format:   uint32(field[9]),
			Offset:   uint32(field[10]),
		})
	}

	// Stored at full size, a buffer is neither meshopt nor zstd encoded.
	start := entry + 16 + v[4]
	if start < 0 || start+v[5] > len(b) {
		return nil, s, errTruncated
	}
	s.data = b[start : start+v[5]]
	if len(s.data) >= int(buffer.Count)*int(buffer.Stride) {
		buffer.Meshopt, s.zstd = false, false
	}
	return buffer, s, nil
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
	// Move or add the model to the front, then drop the oldest.
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recent = slices.DeleteFunc(a.recent, func(m recentModel) bool { return m.name == name })
	a.recent = slices.Insert(a.recent, 0, recentModel{name, found})
	a.recent = a.recent[:min(len(a.recent), recentModels)]
}

// model answers a model's meshes, mesh groups, levels of detail and the
// texture parameters of every material its draw calls name. The page
// fetches each buffer by position.
func (a *Assets) model(w http.ResponseWriter, r *http.Request) error {
	// Read the model's meshes and keep them for its buffer requests.
	name := r.PathValue("name")
	blocks, err := a.read(name)
	if err != nil {
		return err
	}
	found, err := meshes(blocks)
	if err != nil {
		return fail(http.StatusUnprocessableEntity, err)
	}
	a.remember(name, found)

	// Name its mesh groups.
	data, _ := decodeTag(blocks, "DATA")
	out := &Model{
		DefaultGroups: uint64(data.number("m_nDefaultMeshGroupMask")),
		Lods:          1,
		Materials:     map[string]*Material{},
		Collision:     collision(blocks),
	}
	for _, group := range data.list("m_meshGroups") {
		out.Groups = append(out.Groups, asString(group))
	}

	// Describe the meshes, count the levels of detail, and read each material
	// the draw calls name once.
	for _, m := range found {
		out.Meshes = append(out.Meshes, m.desc)
		out.Lods = max(out.Lods, uint32(bits.Len64(m.desc.LodMask)))
		for _, call := range m.desc.DrawCalls {
			if _, seen := out.Materials[call.Material]; call.Material != "" && !seen {
				out.Materials[call.Material] = a.material(call.Material)
			}
		}
	}
	return writeMessage(w, out)
}

// buffer answers one mesh buffer's bytes, meshopt-encoded when the model
// says so; the page decodes them. The mesh is its position in the Model and
// kind is "vertex" or "index".
func (a *Assets) buffer(w http.ResponseWriter, r *http.Request) error {
	// Find the buffer by position.
	found, err := a.modelMeshes(r.PathValue("name"))
	if err != nil {
		return fail(http.StatusNotFound, err)
	}
	m, _ := strconv.Atoi(r.PathValue("mesh"))
	i, _ := strconv.Atoi(r.PathValue("index"))
	if m < 0 || m >= len(found) {
		return fail(http.StatusNotFound, errors.New("no such mesh"))
	}
	buffers := found[m].vertex
	if r.PathValue("kind") == "index" {
		buffers = found[m].index
	}
	if i < 0 || i >= len(buffers) {
		return fail(http.StatusNotFound, errors.New("no such buffer"))
	}

	// Remove its zstd layer; meshopt stays for the page.
	data := buffers[i].data
	if buffers[i].zstd {
		if data, err = unzstd(data); err != nil {
			return fail(http.StatusUnprocessableEntity, err)
		}
	}
	return writeBytes(w, "application/octet-stream", data)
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
