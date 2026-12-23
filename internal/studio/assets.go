package studio

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"math/bits"
	"net/http"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/klauspost/compress/zstd"
	"github.com/paralin/modlock/source2/kv3"
	"github.com/paralin/modlock/source2/resource"
	"github.com/paralin/modlock/source2/texture"
	"github.com/paralin/modlock/source2/vpk"
	"github.com/pkg/errors"
)

// Assets serves the game's own files from the player's install, read where
// they lie: it never copies, converts or caches them on disk. The page
// decodes vertex and index buffers and uploads textures in their stored GPU
// formats, so the server does no pixel or vertex work.
type Assets struct {
	// archives are the archives read over the game's, the game's own
	// pak01_dir.vpk and then each map's, or none when err says why one could
	// not be opened. The first that holds a name answers it.
	archives []*vpk.Archive
	err      error

	// game is the game's own archive, one of archives.
	game *vpk.Archive

	// listing is the gzipped Listing, built on the first request.
	listing func() ([]byte, error)

	// mu guards recent, the meshes of the models read last, newest first. A
	// model's buffer requests follow its model request, and a world's
	// several models load at once.
	mu     sync.Mutex
	recent []recentModel
}

// recentModel is one model's meshes, kept for its buffer requests.
type recentModel struct {
	name   string
	meshes []mesh
}

// recentModels is how many models Assets keeps meshes for: more than the
// page loads at once.
const recentModels = 16

// OpenAssets opens the game's archives in game, the install's game/citadel
// directory: pak01_dir.vpk and every map's archive in maps/, under the
// archives at the paths over, whose files win. When pak01 or an archive of
// over cannot be opened, every asset route answers why, so the page can say
// it; an installed map's archive that cannot be opened is left out.
func OpenAssets(game string, over ...string) *Assets {
	// Open the archives whose names win, then the game's own.
	a := &Assets{}
	for _, path := range append(slices.Clone(over), filepath.Join(game, "pak01_dir.vpk")) {
		archive, err := vpk.OpenArchive(path)
		if err != nil {
			return Unavailable(err)
		}
		a.archives, a.game = append(a.archives, archive), archive
	}
	a.listing = sync.OnceValues(a.buildListing)

	// Then each map's, which holds the map's world and its own models.
	maps, _ := filepath.Glob(filepath.Join(game, "maps", "*.vpk"))
	for _, path := range maps {
		if archive, err := vpk.OpenArchive(path); err == nil {
			a.archives = append(a.archives, archive)
		}
	}
	return a
}

// Worlds returns the archive paths of the worlds, one for each compiled map,
// in the archive at path.
func Worlds(path string) ([]string, error) {
	archive, err := vpk.OpenArchive(path)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(archive.Names(), func(name string) bool {
		return !strings.HasSuffix(name, "/world.vwrld_c")
	}), nil
}

// Unavailable returns Assets whose routes all answer err, for a player whose
// install could not be found.
func Unavailable(err error) *Assets {
	return &Assets{err: err}
}

// Err returns why the archive could not be opened, or nil.
func (a *Assets) Err() error {
	return a.err
}

// Reason returns why the archive could not be opened, or empty when available.
func (a *Assets) Reason() string {
	if a.err == nil {
		return ""
	}
	return a.err.Error()
}

// routes adds the asset routes to mux.
func (a *Assets) routes(mux *http.ServeMux) {
	// Keep every asset request readable when the install is unavailable.
	if a.err != nil {
		mux.HandleFunc("GET /api/assets/", func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, a.err.Error(), http.StatusServiceUnavailable)
		})
		return
	}

	// Register the archive listing and each supported preview.
	mux.HandleFunc("GET /api/assets/list", a.list)
	mux.HandleFunc("GET /api/assets/model/{name...}", a.model)
	mux.HandleFunc("GET /api/assets/sound/{name...}", a.sound)
	mux.HandleFunc("GET /api/assets/buffer/{mesh}/{kind}/{index}/{name...}", a.buffer)
	mux.HandleFunc("GET /api/assets/texture/{name...}", a.texture)

	// Serve texture mip payloads and structured resource data.
	mux.HandleFunc("GET /api/assets/mips/{from}/{name...}", a.mips)
	mux.HandleFunc("GET /api/assets/resource/{name...}", a.resource)
	mux.HandleFunc("GET /api/assets/world/{name...}", a.world)
}

// list answers the archive's Listing, gzipped.
func (a *Assets) list(w http.ResponseWriter, r *http.Request) {
	data, err := a.listing()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Encoding", "gzip")
	writeBytes(w, "application/x-protobuf", data)
}

// buildListing encodes and gzips the archives' file list, grouped by
// directory.
func (a *Assets) buildListing() ([]byte, error) {
	// Sort the names so each directory's files are adjacent.
	var names []string
	for _, archive := range a.archives {
		names = append(names, archive.Names()...)
	}
	slices.Sort(names)
	names = slices.Compact(names)
	listing := &Listing{Files: make([]*File, 0, len(names))}
	dirs := map[string]uint32{}
	for _, name := range names {
		dir, base := path.Split(name)
		dir = strings.TrimSuffix(dir, "/")
		index, ok := dirs[dir]
		if !ok {
			index = uint32(len(listing.Dirs))
			dirs[dir] = index
			listing.Dirs = append(listing.Dirs, dir)
		}
		size, _ := a.archiveOf(name).Size(name)
		listing.Files = append(listing.Files, &File{Dir: index, Name: base, Size: uint64(size)})
	}

	// Encode and compress it once for every page that asks.
	data, err := listing.MarshalVT()
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&out, gzip.BestCompression)
	_, _ = zw.Write(data)
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// Match returns the archive's files that match pattern, in path.Match's
// syntax where * stops at a slash, sorted and without repeats.
func (a *Assets) Match(pattern string) ([]string, error) {
	if a.err != nil {
		return nil, a.err
	}
	pattern = strings.ToLower(pattern)
	if _, err := path.Match(pattern, ""); err != nil {
		return nil, err
	}
	var names []string
	for _, archive := range a.archives {
		for _, name := range archive.Names() {
			if ok, _ := path.Match(pattern, name); ok {
				names = append(names, name)
			}
		}
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}

// archiveOf returns the first archive holding name, or the game's own when
// none does, which then reports the file missing.
func (a *Assets) archiveOf(name string) *vpk.Archive {
	name = strings.ToLower(name)
	for _, archive := range a.archives {
		if _, ok := archive.Size(name); ok {
			return archive
		}
	}
	return a.game
}

// read reads a compiled resource's blocks.
func (a *Assets) read(name string) ([]byte, []resource.Block, error) {
	data, err := a.archiveOf(name).ReadFile(name)
	if err != nil {
		return nil, nil, err
	}
	blocks, err := resource.Read(data)
	return data, blocks, err
}

// decodeBlock decodes the KeyValues3 block at index.
func decodeBlock(blocks []resource.Block, index int) (map[string]any, error) {
	if index < 0 || index >= len(blocks) {
		return nil, errors.Errorf("no block %d", index)
	}
	value, err := kv3.Decode(blocks[index].Data)
	if err != nil {
		return nil, err
	}
	object, _ := value.(map[string]any)
	return object, nil
}

// decodeTag decodes the first KeyValues3 block tagged tag.
func decodeTag(blocks []resource.Block, tag string) (map[string]any, error) {
	for index, block := range blocks {
		if block.Tag == tag {
			return decodeBlock(blocks, index)
		}
	}
	return nil, errors.Errorf("no %s block", tag)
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
	ctrl, err := decodeTag(blocks, "CTRL")
	if err != nil {
		if !slices.ContainsFunc(blocks, func(b resource.Block) bool { return b.Tag == "CTRL" }) {
			return nil, nil
		}
		return nil, err
	}
	// DATA holds each mesh's level of detail and mesh group masks, by mesh
	// index. A mesh without them draws at the finest level in every group.
	data, _ := decodeTag(blocks, "DATA")
	lods, groups := kv3.List(data["m_refLODGroupMasks"]), kv3.List(data["m_refMeshGroupMasks"])
	var out []mesh
	for _, item := range kv3.List(ctrl["embedded_meshes"]) {
		desc, _ := item.(map[string]any)
		if desc == nil {
			continue
		}
		m, dataBlock, meshIndex, ok := readMesh(blocks, desc)
		if !ok {
			continue
		}
		m.desc.LodMask, m.desc.GroupMask = 1, ^uint64(0)
		if meshIndex < len(lods) {
			m.desc.LodMask = uint64(kv3.Number(lods[meshIndex]))
		}
		if meshIndex < len(groups) {
			m.desc.GroupMask = uint64(kv3.Number(groups[meshIndex]))
		}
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
	_, blocks, err := a.read(name)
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
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recent = slices.DeleteFunc(a.recent, func(m recentModel) bool { return m.name == name })
	a.recent = slices.Insert(a.recent, 0, recentModel{name, found})
	a.recent = a.recent[:min(len(a.recent), recentModels)]
}

// model answers a model's meshes, mesh groups, levels of detail and the
// texture parameters of every material its draw calls name. The page
// fetches each buffer by position.
func (a *Assets) model(w http.ResponseWriter, r *http.Request) {
	// Read the model's meshes and keep them for its buffer requests.
	name := r.PathValue("name")
	_, blocks, err := a.read(name)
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

// material returns a material's shader and parameters, or an empty material
// when it cannot be read.
func (a *Assets) material(name string) *Material {
	out := &Material{
		Textures: map[string]string{},
		Ints:     map[string]int64{},
		Floats:   map[string]float32{},
		Vectors:  map[string]*Vector{},
	}
	_, blocks, err := a.read(name + "_c")
	if err != nil {
		return out
	}
	data, err := decodeTag(blocks, "DATA")
	if err != nil {
		return out
	}
	out.Shader, _ = data["m_shaderName"].(string)
	for _, item := range kv3.List(data["m_textureParams"]) {
		param, _ := item.(map[string]any)
		key, _ := param["m_name"].(string)
		if value, _ := param["m_pValue"].(string); key != "" && value != "" {
			out.Textures[key] = value + "_c"
		}
	}

	// Read its features and numbers.
	params := func(field string, set func(key string, param map[string]any)) {
		for _, item := range kv3.List(data[field]) {
			param, _ := item.(map[string]any)
			if key, _ := param["m_name"].(string); key != "" {
				set(key, param)
			}
		}
	}
	params("m_intParams", func(key string, p map[string]any) { out.Ints[key] = int64(kv3.Number(p["m_nValue"])) })
	params("m_floatParams", func(key string, p map[string]any) { out.Floats[key] = float32(kv3.Number(p["m_flValue"])) })
	params("m_vectorParams", func(key string, p map[string]any) {
		v := kv3.List(p["m_value"])
		at := func(i int) float32 {
			if i < len(v) {
				return float32(kv3.Number(v[i]))
			}
			return 0
		}
		out.Vectors[key] = &Vector{X: at(0), Y: at(1), Z: at(2), W: at(3)}
	})
	return out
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

// unzstd removes a buffer's zstd layer.
func unzstd(data []byte) ([]byte, error) {
	decoder, err := zstd.NewReader(nil)
	if err != nil {
		return nil, err
	}
	defer decoder.Close()
	return decoder.DecodeAll(data, nil)
}

// readTexture reads a texture's header and locates its mips.
func (a *Assets) readTexture(name string) (*texture.Texture, error) {
	data, err := a.archiveOf(name).ReadFile(name)
	if err != nil {
		return nil, err
	}
	return texture.Read(data)
}

// texture answers a texture's header.
func (a *Assets) texture(w http.ResponseWriter, r *http.Request) {
	t, err := a.readTexture(r.PathValue("name"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	_, served := t.MipSize(0)
	writeMessage(w, &Texture{
		Width:        uint32(t.Width),
		Height:       uint32(t.Height),
		Depth:        uint32(t.Depth),
		Format:       uint32(t.Format),
		Mips:         uint32(t.Mips),
		Cube:         t.Flags&texture.FlagCube != 0,
		Volume:       t.Flags&texture.FlagVolume != 0,
		Served:       served,
		AverageColor: t.Reflectivity(),
	})
}

// mips answers the stored bytes of every mip from the given one down to the
// smallest, smallest first as the file stores them: one range of the file,
// read in place.
func (a *Assets) mips(w http.ResponseWriter, r *http.Request) {
	// Read the header.
	from, _ := strconv.Atoi(r.PathValue("from"))
	t, err := a.readTexture(r.PathValue("name"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	// Answer the range, or why the mip cannot be served.
	stored, err := t.Stored(from)
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	writeBytes(w, "application/octet-stream", stored)
}

// resource answers a resource's block tags and its KeyValues3 blocks as
// JSON.
func (a *Assets) resource(w http.ResponseWriter, r *http.Request) {
	// Decode every block that is KeyValues3.
	_, blocks, err := a.read(r.PathValue("name"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	out := &Resource{}
	decoded := map[string]any{}
	for _, block := range blocks {
		out.Blocks = append(out.Blocks, block.Tag)
		if value, err := kv3.Decode(block.Data); err == nil {
			decoded[block.Tag] = value
		}
	}

	// Indent the JSON for reading.
	text, err := json.MarshalIndent(decoded, "", "  ")
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	out.Json = string(text)
	writeMessage(w, out)
}

// writeMessage writes message as the response in the protobuf binary
// encoding.
func writeMessage(w http.ResponseWriter, message interface{ MarshalVT() ([]byte, error) }) {
	data, err := message.MarshalVT()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeBytes(w, "application/x-protobuf", data)
}

// writeBytes writes data as the response. The archive does not change while
// the server runs, so the browser may keep every answer.
func writeBytes(w http.ResponseWriter, contentType string, data []byte) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "max-age=3600")
	_, _ = w.Write(data)
}
