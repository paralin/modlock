package project

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing/fstest"

	"github.com/paralin/modlock/check"
	"github.com/paralin/modlock/internal/fileretry"
	"github.com/paralin/modlock/source2/panorama"
	"github.com/paralin/modlock/source2/vpk"
	"github.com/pkg/errors"
)

// ContentDir is a project's directory of client content: the files of the
// mod's content addon, without the addon's name. A file at
// content/<kind>/<path>, such as content/layout/inventory.xml, builds to
// panorama/<kind>/<addon>/<path> in the built mod, and one in an asset kind,
// such as content/models/pawn.vmdl_c, to models/<addon>/pawn.vmdl_c. Materials
// and shaders build under the mod's check.AssetName instead, and models and
// particles under both. A scene panel's compiled map archive,
// content/maps/board.vpk, builds to maps/scene-<slug>/board.vpk, which sits
// loose beside the addon archive on the game's search path.
const ContentDir = "content"

// addonToken matches a path to one of the addon's own files, which a layout,
// script or style sheet writes with {addon} in place of the addon's name, as
// in file://{resources}/scripts/{addon}/inventory.js or
// file://{images}/{addon}/mark.png.
var addonToken = regexp.MustCompile(`(\{resources\}/[\w.-]+/|\{images\}/)\{addon\}/`)

// resourceSource matches the extension of a Source 2 resource's source, such
// as .vmdl or .vmap, which the game loads only as its compiled _c form.
var resourceSource = regexp.MustCompile(`^\.v[a-z0-9]+$`)

// uncompiled reports whether the content file rest of kind is a source the
// game never loads and the build does not compile: anything but a compiled
// resource among the assets, anything but one, a .png or an .svg among the
// images, anything but a compiled map archive under maps/, or a resource's
// source anywhere. A content addon carries only what a player's game reads,
// since each new addon is a new mount in every game.
func uncompiled(kind, rest string) bool {
	// Shaders and maps each have a compiled form of their own.
	if kind == check.ShadersDir {
		ext := path.Ext(rest)
		return ext != ".vcs" && ext != ".ini"
	}
	if kind == check.MapsDir {
		return path.Ext(rest) != ".vpk"
	}

	// The build compiles .png and .svg images; other assets come compiled.
	if kind == "images" {
		if ext := path.Ext(rest); ext == ".png" || ext == ".svg" {
			return false
		}
	}
	if kind == "images" || slices.Contains(check.AssetDirs, kind) {
		return !strings.HasSuffix(rest, "_c")
	}
	return resourceSource.MatchString(path.Ext(rest))
}

// checkSceneMapArchive verifies that a scene panel map placed at
// content/maps/<rest> has a valid scene map path for slug and is a VPK
// compiled at maps/scene-<slug>/<name>.vmap_c.
func checkSceneMapArchive(slug, rest string, data []byte) error {
	// Check the target path under maps/scene-<slug>/.
	place := path.Join(check.MapsDir, check.SceneMaps(slug), rest)
	_, mapName, ok := check.SceneMap(place)
	if !ok {
		return errors.Errorf("%s/%s/%s: name scene panel maps with lowercase letters, digits, underscores or hyphens ending in .vpk", ContentDir, check.MapsDir, rest)
	}

	// Check the VPK directory tree for the map compiled at its scene path.
	paths, err := vpk.Paths(bytes.NewReader(data))
	if err != nil {
		return errors.Wrapf(err, "read %s/%s/%s", ContentDir, check.MapsDir, rest)
	}
	compiled := path.Join(check.MapsDir, mapName+".vmap_c")
	if _, ok := paths[compiled]; !ok {
		return errors.Errorf(
			"%s/%s/%s has no %s; save the map source as %s/%s.vmap before compiling it",
			ContentDir, check.MapsDir, rest, compiled, check.MapsDir, mapName,
		)
	}
	return nil
}

// contentSource is one file of a project's content directory.
type contentSource struct {
	// kind is the directory for its kind, such as layout.
	kind string
	// rest is its path in that directory.
	rest string
	// data is its content.
	data []byte
}

// buildContent compiles the project's content directory into the built mod's,
// replacing the previous one, and names the content addon in the manifest; a
// failed build leaves the content in place. A project without content ships
// none.
func (p *Project) buildContent() error {
	// Name the addon by a digest of the sources, so a release whose content
	// did not change keeps the addon a running game already mounted.
	read, err := p.readContent()
	if err != nil {
		return err
	}
	p.Manifest.ContentAddon = ""
	if len(read) != 0 {
		digest := sha256.New()
		for _, src := range read {
			fmt.Fprintf(digest, "%s/%s\x00%d\x00", src.kind, src.rest, len(src.data))
			digest.Write(src.data)
		}
		p.Manifest.ContentAddon = check.AddonName(p.Manifest.GetSlug(), digest.Sum(nil))
	}
	addon := check.Addon(p.Manifest)

	// Place each source in the addon, naming the addon in it.
	sources := fstest.MapFS{}
	for _, src := range read {
		data := src.data
		switch path.Ext(src.rest) {
		case ".xml", ".js", ".css":
			data = addonToken.ReplaceAll(data, []byte("${1}"+addon+"/"))
		}
		for _, place := range check.ContentPaths(src.kind, p.Manifest.GetSlug(), addon, src.rest) {
			sources[place] = &fstest.MapFile{Data: data}
		}
	}
	compiled, err := panorama.CompileTree(addon, sources, p.Stock)
	if err != nil {
		return err
	}
	return errors.Wrap(p.replaceContent(compiled), "write the content")
}

// readContent reads each file of the content directory, in the walk's lexical
// order, and refuses one the game cannot load. Hidden files, such as an
// editor's, stay out, as the watch skips them.
func (p *Project) readContent() ([]contentSource, error) {
	var read []contentSource
	root := filepath.Join(p.Dir, ContentDir)
	err := filepath.WalkDir(root, func(file string, entry fs.DirEntry, err error) error {
		// Skip a missing root, dotfiles and non-regular entries.
		switch {
		case file == root && errors.Is(err, fs.ErrNotExist):
			return nil
		case err != nil:
			return err
		case strings.HasPrefix(entry.Name(), "."):
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		case !entry.Type().IsRegular():
			return nil
		}

		// Read the file its place says it is.
		name, err := filepath.Rel(root, file)
		if err != nil {
			return err
		}
		src, err := readSource(p.Manifest.GetSlug(), file, filepath.ToSlash(name))
		if err != nil {
			return err
		}
		read = append(read, src)
		return nil
	})
	return read, err
}

// readSource reads file, at name in the content directory of the mod slug, and
// refuses one the game cannot load.
func readSource(slug, file, name string) (contentSource, error) {
	// Parse the content kind and refuse uncompiled sources.
	kind, rest, ok := strings.Cut(name, "/")
	if !ok {
		return contentSource{}, errors.Errorf("%s/%s: put it in a directory for its kind, such as %s/layout/ or %s/models/", ContentDir, name, ContentDir, ContentDir)
	}
	if uncompiled(kind, rest) {
		if kind == check.MapsDir {
			return contentSource{}, errors.Errorf(
				"%s/%s: ship a scene panel map as a compiled .vpk archive compiled from %s/%s/<name>.vmap, not loose files",
				ContentDir, name, check.MapsDir, check.SceneMaps(slug),
			)
		}
		return contentSource{}, errors.Errorf(
			"%s/%s is a source the game cannot load: ship it compiled, as a _c resource, and keep sources such as a Hammer map's outside %s/",
			ContentDir, name, ContentDir,
		)
	}

	// Read the file and verify scene map archives match their scene path.
	data, err := os.ReadFile(file)
	if err != nil {
		return contentSource{}, errors.Wrap(err, "read the content")
	}
	if kind == check.MapsDir {
		if err := checkSceneMapArchive(slug, rest, data); err != nil {
			return contentSource{}, err
		}
	}
	return contentSource{kind, rest, data}, nil
}

// replaceContent stages the compiled content, then replaces the previous
// content with it.
func (p *Project) replaceContent(compiled fstest.MapFS) error {
	// Stage it.
	staged := filepath.Join(p.Output(), ".content.tmp")
	if err := os.RemoveAll(staged); err != nil {
		return err
	}
	defer os.RemoveAll(staged)
	for name, file := range compiled {
		target := filepath.Join(staged, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(target, file.Data, 0o644); err != nil {
			return err
		}
	}

	// Move each directory over the previous one.
	for _, dir := range check.AddonDirs() {
		// The maps directory also holds the played map, which shipMap owns,
		// so only the scene maps are replaced there.
		if dir == check.MapsDir {
			dir = path.Join(dir, check.SceneMaps(p.Manifest.GetSlug()))
		}
		final := filepath.Join(p.Output(), filepath.FromSlash(dir))
		if err := os.RemoveAll(final); err != nil {
			return err
		}
		from := filepath.Join(staged, filepath.FromSlash(dir))
		if _, err := os.Stat(from); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(final), 0o755); err != nil {
			return err
		}
		if err := fileretry.Rename(from, final); err != nil {
			return err
		}
	}
	return nil
}
