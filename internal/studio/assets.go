package studio

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"net/http"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/paralin/modlock/source2/kv3"
	"github.com/paralin/modlock/source2/resource"
	"github.com/paralin/modlock/source2/vpk"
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
	// err says why every route fails, or is nil.
	err error

	// game is the game's own archive, one of archives.
	game *vpk.Archive

	// listing is the gzipped Listing, built on the first request.
	listing func() ([]byte, error)

	// mu guards recent, the meshes of the models read last, newest first. A
	// model's buffer requests follow its model request, and a world's
	// several models load at once.
	mu sync.Mutex
	// recent holds those models.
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
	// Answer every request with the reason when the install is unavailable.
	if a.err != nil {
		mux.HandleFunc("GET /api/assets/", answer(func(http.ResponseWriter, *http.Request) error {
			return fail(http.StatusServiceUnavailable, a.err)
		}))
		return
	}

	// Serve the listing and each kind of file.
	for pattern, respond := range map[string]func(http.ResponseWriter, *http.Request) error{
		"list":                                   a.list,
		"model/{name...}":                        a.model,
		"sound/{name...}":                        a.sound,
		"buffer/{mesh}/{kind}/{index}/{name...}": a.buffer,
		"texture/{name...}":                      a.texture,
		"mips/{from}/{name...}":                  a.mips,
		"resource/{name...}":                     a.resource,
		"world/{name...}":                        a.world,
	} {
		mux.HandleFunc("GET /api/assets/"+pattern, answer(respond))
	}
}

// list answers the archive's Listing, gzipped.
func (a *Assets) list(w http.ResponseWriter, _ *http.Request) error {
	data, err := a.listing()
	if err != nil {
		return err
	}
	w.Header().Set("Content-Encoding", "gzip")
	return writeBytes(w, "application/x-protobuf", data)
}

// names returns the names in every archive that keep accepts, sorted and
// without repeats.
func (a *Assets) names(keep func(name string) bool) []string {
	var names []string
	for _, archive := range a.archives {
		for _, name := range archive.Names() {
			if keep(name) {
				names = append(names, name)
			}
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// buildListing encodes and gzips the archives' file list, grouped by
// directory.
func (a *Assets) buildListing() ([]byte, error) {
	// Name each directory once, in the order of the sorted names.
	names := a.names(func(string) bool { return true })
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
	err = zw.Close()
	return out.Bytes(), err
}

// Match returns the archive's files that match pattern, in path.Match's
// syntax where * stops at a slash, sorted and without repeats.
func (a *Assets) Match(pattern string) ([]string, error) {
	// Refuse a malformed pattern, which path.Match reports for any name.
	if a.err != nil {
		return nil, a.err
	}
	pattern = strings.ToLower(pattern)
	if _, err := path.Match(pattern, ""); err != nil {
		return nil, err
	}
	return a.names(func(name string) bool {
		ok, _ := path.Match(pattern, name)
		return ok
	}), nil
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

// readFile reads a file, which the request asked for by name.
func (a *Assets) readFile(name string) ([]byte, error) {
	data, err := a.archiveOf(name).ReadFile(name)
	return data, fail(http.StatusNotFound, err)
}

// read reads a compiled resource's blocks.
func (a *Assets) read(name string) ([]resource.Block, error) {
	data, err := a.readFile(name)
	if err != nil {
		return nil, err
	}
	blocks, err := resource.Read(data)
	return blocks, fail(http.StatusNotFound, err)
}

// readData reads a compiled resource's blocks and decodes its DATA block.
func (a *Assets) readData(name string) (fields, []resource.Block, error) {
	blocks, err := a.read(name)
	if err != nil {
		return nil, nil, err
	}
	data, err := decodeTag(blocks, "DATA")
	return data, blocks, fail(http.StatusUnprocessableEntity, err)
}

// resource answers a resource's block tags and its KeyValues3 blocks as
// JSON.
func (a *Assets) resource(w http.ResponseWriter, r *http.Request) error {
	// Decode every block that is KeyValues3.
	blocks, err := a.read(r.PathValue("name"))
	if err != nil {
		return err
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
		return fail(http.StatusUnprocessableEntity, err)
	}
	out.Json = string(text)
	return writeMessage(w, out)
}
