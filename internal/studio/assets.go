package studio

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"net/http"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/paralin/modlock/internal/studio/sound"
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
	// Refuse a malformed pattern, which might not reach its mistake below.
	if a.err != nil {
		return nil, a.err
	}
	pattern = strings.ToLower(pattern)
	if _, err := path.Match(pattern, ""); err != nil {
		return nil, err
	}

	// Match every archive's files.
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

// holds reports whether an archive holds name.
func (a *Assets) holds(name string) bool {
	_, ok := a.archiveOf(name).Size(strings.ToLower(name))
	return ok
}

// read reads a compiled resource's blocks.
func (a *Assets) read(name string) ([]resource.Block, error) {
	data, err := a.archiveOf(name).ReadFile(name)
	if err != nil {
		return nil, err
	}
	return resource.Read(data)
}

// readData decodes the DATA block of a compiled resource.
func (a *Assets) readData(name string) (map[string]any, error) {
	blocks, err := a.read(name)
	if err != nil {
		return nil, err
	}
	return decodeTag(blocks, "DATA")
}

// decodeBlock decodes the KeyValues3 block at index.
func decodeBlock(blocks []resource.Block, index int) (map[string]any, error) {
	// Refuse an index past the blocks, which a damaged file may hold.
	if index < 0 || index >= len(blocks) {
		return nil, errors.Errorf("no block %d", index)
	}

	// Decode it, taking anything but an object as an empty one.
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

// material returns a material's shader and parameters, or an empty material
// when it cannot be read.
func (a *Assets) material(name string) *Material {
	// Read its shader.
	out := &Material{
		Textures: map[string]string{},
		Ints:     map[string]int64{},
		Floats:   map[string]float32{},
		Vectors:  map[string]*Vector{},
	}
	data, err := a.readData(name + "_c")
	if err != nil {
		return out
	}
	out.Shader, _ = data["m_shaderName"].(string)

	// Read its textures, features and numbers, leaving out any without a name.
	params := func(field string, set func(key string, param map[string]any)) {
		for _, item := range kv3.List(data[field]) {
			param, _ := item.(map[string]any)
			if key, _ := param["m_name"].(string); key != "" {
				set(key, param)
			}
		}
	}
	params("m_textureParams", func(key string, p map[string]any) {
		if value, _ := p["m_pValue"].(string); value != "" {
			out.Textures[key] = value + "_c"
		}
	})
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

// texturePrefixBytes bounds the initial VPK prefix read for .vtex_c headers
// and low-resolution mips (up to 256 KiB payload plus resource header overhead).
const texturePrefixBytes int64 = 400_000

// readTexture reads a texture's full file, header, and mips.
func (a *Assets) readTexture(name string) (*texture.Texture, error) {
	data, err := a.archiveOf(name).ReadFile(name)
	if err != nil {
		return nil, err
	}
	return texture.Read(data)
}

// readTexturePrefix reads at most texturePrefixBytes of a texture, which
// suffices for the header and smallest-first mips up to 256 KiB without
// loading multi-MB top mips from disk.
func (a *Assets) readTexturePrefix(name string) (*texture.Texture, error) {
	data, err := a.archiveOf(name).ReadPrefix(name, texturePrefixBytes)
	if err != nil {
		return nil, err
	}
	return texture.Read(data)
}

// texture answers a texture's header.
func (a *Assets) texture(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	t, err := a.readTexturePrefix(name)
	if err != nil {
		t, err = a.readTexture(name)
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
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
		Ycocg:        t.YCoCg(),
	})
}

// mips answers the stored bytes of every mip from the given one down to the
// smallest, smallest first as the file stores them: one range of the file,
// read in place.
func (a *Assets) mips(w http.ResponseWriter, r *http.Request) {
	// Try the bounded prefix read first; fall back to full ReadFile if the
	// requested mip range extends past texturePrefixBytes.
	from, _ := strconv.Atoi(r.PathValue("from"))
	name := r.PathValue("name")
	if t, err := a.readTexturePrefix(name); err == nil {
		if stored, err := t.Stored(from); err == nil {
			writeBytes(w, "application/octet-stream", stored)
			return
		}
	}
	t, err := a.readTexture(name)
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

// sound answers what a sound holds, or its audio for a browser to play.
func (a *Assets) sound(w http.ResponseWriter, r *http.Request) {
	// Read only the selected archive entry; sounds are never cached on disk.
	name := r.PathValue("name")
	data, err := a.archiveOf(name).ReadFile(name)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	header, audio, err := sound.Read(data)
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	if r.URL.Query().Get("audio") != "1" {
		writeMessage(w, &Sound{
			Format:      header.Format,
			SampleRate:  header.SampleRate,
			Channels:    header.Channels,
			Duration:    header.Duration,
			Unavailable: header.Unavailable,
		})
		return
	}
	if header.Unavailable != "" {
		http.Error(w, header.Unavailable, http.StatusUnprocessableEntity)
		return
	}

	// ServeContent handles byte ranges used by the browser to seek and resume.
	mime, extension := "audio/wav", ".wav"
	if header.Format == sound.MP3 {
		mime, extension = "audio/mpeg", ".mp3"
	}
	w.Header().Set("Content-Type", mime)
	http.ServeContent(w, r, "sound"+extension, time.Time{}, bytes.NewReader(audio))
}

// resource answers a resource's block tags and its KeyValues3 blocks as
// JSON.
func (a *Assets) resource(w http.ResponseWriter, r *http.Request) {
	// Decode every block that is KeyValues3.
	blocks, err := a.read(r.PathValue("name"))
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
