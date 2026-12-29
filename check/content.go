package check

import (
	"encoding/hex"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/paralin/modlock/moddata/files"
	"github.com/paralin/modlock/source2/kv3"
	"github.com/paralin/modlock/source2/panorama"
	"github.com/paralin/modlock/src/wasm"
	"github.com/pkg/errors"
)

// ContentDir is the built mod's directory of client content: the panorama
// directory of the mod's content addon, which a player's game mounts while it
// plays the mod.
const ContentDir = "panorama"

// MapsDir is the directory of a project, and of its built mod, that holds the
// map the mod plays on when the mod ships its own: maps/<map>.vpk, which the
// session mounts beside the content addon, and maps/<map>.bsp for the Quake
// collision its movement model walks on.
const MapsDir = "maps"

// ModMapPrefix starts the name of every map a mod ships. Hyperline plays any
// other map as a stock Deadlock map, which the mod may not replace.
const ModMapPrefix = "hl_"

// StockMaps are the Deadlock maps a mod may play without shipping one.
var StockMaps = []string{"dl_midtown"}

// MapName reports whether name, mod.json's map, is a map every player has: a
// stock Deadlock map, or an hl_ map the mod ships. No map plays dl_midtown.
// A map compiled into the game's own citadel/maps under another name loads
// for its author and fails for everyone else.
func MapName(name string) error {
	if name == "" || strings.HasPrefix(name, ModMapPrefix) || slices.Contains(StockMaps, name) {
		return nil
	}
	return errors.Errorf(
		"mod.json's map %q is not a Deadlock map; name the mod's own map %s<name> and put it in %s/%s<name>.vpk",
		name, ModMapPrefix, MapsDir, ModMapPrefix,
	)
}

// Map checks that the built mod in dist plays a map every player has: a stock
// map, or an hl_ map whose maps/<map>.vpk the build ships.
func Map(dist fs.FS, name string) error {
	if err := MapName(name); err != nil || !strings.HasPrefix(name, ModMapPrefix) {
		return err
	}
	shipped := path.Join(MapsDir, name+".vpk")
	if _, err := fs.Stat(dist, shipped); err != nil {
		return errors.Errorf("mod.json plays the map %s, but the build has no %s; put the compiled map in the project's %s", name, shipped, shipped)
	}
	return nil
}

// modelsDir and particlesDir are the built mod's directories of compiled models
// and particle systems.
const (
	modelsDir    = "models"
	particlesDir = "particles"
)

// MaterialsDir is the built mod's directory of compiled materials.
const MaterialsDir = "materials"

// ShadersDir is the built mod's directory of compiled shaders, mounted flat
// beneath shaderVFXDir.
const ShadersDir = "shaders"

// shaderVFXDir is the directory inside ShadersDir the game loads shaders from.
const shaderVFXDir = "vfx"

// AssetDirs are the built mod's directories of compiled game resources that
// its content addon carries beside the Panorama content, each under the
// addon's name, as models/<addon>/pawn.vmdl_c, except that materials and
// shaders use the mod's AssetName, and models and particles lie under both. A
// mod's code names a model or particle system with {addon} in the path, such as
// models/{addon}/pawn.vmdl. The maps directory carries only the scene maps,
// under SceneMaps; the map the mod plays on stays a separate archive at the
// directory's root.
var AssetDirs = []string{modelsDir, MaterialsDir, particlesDir, ShadersDir, MapsDir}

// assetSuffix ends the asset name of a mod whose slug has no hyphen.
const assetSuffix = "-assets"

// AssetName returns the name that the mod slug's materials directory has, and
// its second directories of models and particles, and that its shaders start
// with. A compiled resource embeds the path of each file it uses, so this name
// has to stay the same when a change to the content gives the addon a new
// digest. No stock directory at that depth and no stock shader
// has a hyphen, so a slug with a hyphen is its own asset name. Any other slug
// takes assetSuffix: arena's materials go in materials/arena-assets/. A slug
// that already ends in the suffix takes it again, so that no two mods share a
// name.
func AssetName(slug string) string {
	if !strings.Contains(slug, "-") || strings.HasSuffix(slug, assetSuffix) {
		return slug + assetSuffix
	}
	return slug
}

// ShaderPrefixed reports whether a compiled shader filename already carries
// the mod slug's AssetName as its prefix, <asset name>_ or <asset name>-.
func ShaderPrefixed(name, slug string) bool {
	prefix := AssetName(slug)
	return slug != "" && (strings.HasPrefix(name, prefix+"_") || strings.HasPrefix(name, prefix+"-"))
}

// ContentPath returns the built archive path for a project content source
// content/<kind>/<rest> belonging to slug and addon. Shaders mount flat under
// shaders/vfx/ prefixed by the mod's AssetName, materials under
// materials/<asset name>/, scene maps under maps/scene-<slug>/, other asset
// kinds under <kind>/<addon>/, and Panorama sources under
// panorama/<kind>/<addon>/. ContentName accepts each of these paths.
func ContentPath(kind, slug, addon, rest string) string {
	switch {
	case kind == ShadersDir:
		base := rest
		if slug != "" && !ShaderPrefixed(base, slug) {
			base = AssetName(slug) + "_" + base
		}
		return path.Join(ShadersDir, shaderVFXDir, base)
	case kind == MaterialsDir && slug != "":
		return path.Join(MaterialsDir, AssetName(slug), rest)
	case kind == MapsDir:
		return path.Join(MapsDir, SceneMaps(slug), rest)
	case slices.Contains(AssetDirs, kind):
		return path.Join(kind, addon, rest)
	default:
		return path.Join(ContentDir, kind, addon, rest)
	}
}

// ContentPaths returns every built archive path of a project content source: its
// ContentPath, and for a compiled model or particle system also
// <kind>/<asset name>/. A compiled resource embeds the path of each one it uses,
// such as a particle system its children, and it cannot embed the addon's name,
// which holds a digest of the resource itself. The mod's code can use either
// path. The addon's changes with the content, so a running game that already
// loaded the old file also loads the new one.
func ContentPaths(kind, slug, addon, rest string) []string {
	paths := []string{ContentPath(kind, slug, addon, rest)}
	if slug != "" && (kind == modelsDir || kind == particlesDir) {
		paths = append(paths, path.Join(kind, AssetName(slug), rest))
	}
	return paths
}

// sceneMapsPrefix starts the name of a mod's scene maps directory.
const sceneMapsPrefix = "scene-"

// sceneMapSegment matches one path segment of a scene panel map's name beneath
// maps/scene-<slug>/. Lowercase keeps Windows and VPK paths in agreement.
var sceneMapSegment = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// SceneMaps returns the directory below maps/ that holds the compiled map
// archives the Panorama scene panels of the mod slug draw, as
// maps/scene-<slug>/board.vpk. A compiled map embeds its own path, so the
// directory is named by the slug, which no release changes, rather than by the
// addon's digest. The prefix's hyphen keeps it apart from every stock map and
// every played map, whose names start dl_ or hl_, and from a stock directory,
// none of which holds a hyphen.
func SceneMaps(slug string) string {
	return sceneMapsPrefix + slug
}

// SceneMap parses name when it is a scene panel map archive,
// maps/scene-<slug>/<path>.vpk, returning the mod's slug and the map name
// Source 2 loads (scene-<slug>/<path>). Subdirectories beneath scene-<slug>/
// are allowed, and every segment must use lowercase letters, digits,
// underscores or hyphens.
func SceneMap(name string) (slug, mapName string, ok bool) {
	// Require a clean relative path under maps/scene-<slug>/.
	if files.Name(name) != nil {
		return "", "", false
	}
	rest, prefixed := strings.CutPrefix(name, MapsDir+"/")
	if !prefixed {
		return "", "", false
	}
	dir, rel, found := strings.Cut(rest, "/")
	slug, hasPrefix := strings.CutPrefix(dir, sceneMapsPrefix)
	if !found || !hasPrefix || Slug(slug) != nil {
		return "", "", false
	}

	// Require a .vpk archive whose relative segments are lowercase map names.
	stem, isVPK := strings.CutSuffix(rel, ".vpk")
	if !isVPK || stem == "" {
		return "", "", false
	}
	for segment := range strings.SplitSeq(stem, "/") {
		if !sceneMapSegment.MatchString(segment) {
			return "", "", false
		}
	}
	return slug, dir + "/" + stem, true
}

// MapArchive reports whether name is a file at the root of the maps
// directory, the map the mod plays on, rather than one of its scene maps.
func MapArchive(name string) bool {
	rest, ok := strings.CutPrefix(name, MapsDir+"/")
	return ok && !strings.Contains(rest, "/")
}

// AddonDirs returns every directory of a built mod that goes into its content
// addon: the Panorama content and the asset directories.
func AddonDirs() []string {
	return append([]string{ContentDir}, AssetDirs...)
}

// versionPattern matches a version that can name a directory.
var versionPattern = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+-]{0,63}$`)

// Version reports whether version is a valid mod version.
func Version(version string) error {
	switch {
	case version == "":
		return errors.New("mod.json names no version")
	case !versionPattern.MatchString(version):
		return errors.Errorf("mod.json's version %q must be at most 64 letters, digits, '.', '+' and '-', starting with a letter or digit", version)
	}
	return nil
}

// addonDigestPattern matches the digest that follows the slug in a content
// addon's name.
var addonDigestPattern = regexp.MustCompile(`^[0-9a-f]{8}$`)

// Addon returns the name of the content addon a release of the mod ships: the
// manifest's content_addon, which names the slug and a digest of the content,
// or the slug and version for a mod built without it. Panorama keeps each
// layout it loads for the life of the game, so changed content gets a new
// name, while a release that changes only code keeps the addon the game
// already loaded. A slug belongs to one mod.
func Addon(manifest *wasm.Manifest) string { return manifest.AddonName() }

// AddonName returns the content addon name of the mod slug whose content
// sources have digest, the SHA-256 the build takes of them.
func AddonName(slug string, digest []byte) string {
	return slug + "-" + hex.EncodeToString(digest[:4])
}

// AddonSlug returns the slug of the mod whose content addon is addon, as
// AddonName builds it, or false for a name that does not end in a digest.
func AddonSlug(addon string) (string, bool) {
	at := strings.LastIndex(addon, "-")
	if at <= 0 || !addonDigestPattern.MatchString(addon[at+1:]) {
		return "", false
	}
	return addon[:at], true
}

// ContentAddon reports whether manifest's content_addon is empty or names an
// addon of its own mod: its slug and an eight digit digest.
func ContentAddon(manifest *wasm.Manifest) error {
	// A mod without client content names none.
	addon := manifest.GetContentAddon()
	if addon == "" {
		return nil
	}

	// The addon is the slug and the digest AddonName gives.
	digest, ok := strings.CutPrefix(addon, manifest.GetSlug()+"-")
	if !ok || !addonDigestPattern.MatchString(digest) {
		return errors.Errorf("mod.json's content addon %q must be the slug %q and eight hex digits", addon, manifest.GetSlug())
	}
	return nil
}

// addonPattern matches a content addon's name: a slug, a hyphen, then the
// digest AddonName gives or the version Addon falls back to. No directory of
// the game's own at an addon's depth holds a hyphen, so an addon's files never
// land on a stock path.
var addonPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*-[0-9A-Za-z][0-9A-Za-z.+-]{0,63}$`)

// ContentName checks that name is a file a content addon may carry: a name
// files.Name accepts, inside an addon's directory, panorama/<kind>/<addon>/
// or <asset dir>/<addon>/, a scene panel map archive under
// maps/scene-<slug>/<name>.vpk, or the archive of a map a mod ships,
// maps/hl_<map>.vpk. It returns the addon the file belongs to, the scene maps
// directory, or "" for a played map archive. Content that comes from another
// host or a publisher meets this before any of it reaches a disk or a mount,
// so it neither leaves its package nor replaces a file of the game's or of
// another addon.
func ContentName(name string) (string, error) {
	// Reject unsafe paths, and validate map archives under maps/.
	if err := files.Name(name); err != nil {
		return "", err
	}
	if rest, ok := strings.CutPrefix(name, MapsDir+"/"); ok {
		if slug, _, ok := SceneMap(name); ok {
			return SceneMaps(slug), nil
		}
		if strings.Contains(rest, "/") {
			return "", errors.Errorf("%s is outside the mod's scene maps; a scene panel's map goes in %s/%s<slug>/<name>.vpk", name, MapsDir, sceneMapsPrefix)
		}
		if !strings.HasPrefix(rest, ModMapPrefix) || path.Ext(rest) != ".vpk" {
			return "", errors.Errorf("%s is not a mod's map; a mod ships its map as %s/%s<name>.vpk", name, MapsDir, ModMapPrefix)
		}
		return "", nil
	}

	// The addon's name follows the kind below panorama and vfx below shaders,
	// and the asset directory itself elsewhere, and a file follows the addon.
	parts := strings.Split(name, "/")
	depth := 1
	switch {
	case parts[0] == ContentDir:
		depth = 2
	case parts[0] == ShadersDir:
		// Source 2 loads custom shaders flat under shaders/vfx/<name>_*.vcs.
		// No stock shader holds a hyphen, so requiring one, as every AssetName
		// has, prevents replacing any stock shader.
		if len(parts) == 3 && parts[1] == shaderVFXDir && strings.Contains(parts[2], "-") {
			return parts[2], nil
		}
		if len(parts) < 4 || parts[1] != shaderVFXDir {
			return "", errors.Errorf("%s is outside a shader addon directory; a compiled shader is named shaders/vfx/<mod>_<name>.vcs, where <mod> has a hyphen", name)
		}
		depth = 2
	case !slices.Contains(AssetDirs, parts[0]):
		return "", errors.Errorf("%s is outside the content directories, %s", name, strings.Join(AddonDirs(), ", "))
	}
	if len(parts) < depth+2 || !addonPattern.MatchString(parts[depth]) {
		return "", errors.Errorf("%s is outside an addon's directory; client content goes in %s/<kind>/<addon>/ or <asset dir>/<addon>/", name, ContentDir)
	}
	return parts[depth], nil
}

// Content checks that every file in dist's addon directories lies under the
// addon's name, panorama/<kind>/<addon>/ or <asset dir>/<addon>/ (or
// <asset dir>/<asset name>/ for compiled resources whose internal paths use the
// mod's AssetName), so one mod's content never replaces another's or the game's.
func Content(dist fs.FS, addon string) error {
	slug, _ := AddonSlug(addon)
	for _, dir := range AddonDirs() {
		err := fs.WalkDir(dist, dir, func(name string, entry fs.DirEntry, err error) error {
			// A mod without this kind of content has no directory.
			if name == dir && errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil || entry.IsDir() {
				return err
			}
			return contentFile(dir, name, addon, slug)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// contentFile checks that the file name in dir belongs to the content addon
// addon of the mod slug.
func contentFile(dir, name, addon, slug string) error {
	// The played map's files are Map's to check; the maps directory otherwise
	// holds only the mod's own scene maps.
	if MapArchive(name) {
		return nil
	}
	got, err := ContentName(name)
	if dir == MapsDir {
		if err == nil && slug != "" && got == SceneMaps(slug) {
			return nil
		}
		return errors.Errorf("%s is outside the mod's scene maps; a scene panel's map goes in %s/%s/<name>.vpk", name, MapsDir, SceneMaps(slug))
	}

	// A compiled asset may lie under the mod's asset name in place of the addon,
	// and a shader starts with that name.
	named := dir != ContentDir && slug != "" && got == AssetName(slug)
	prefixed := dir == ShadersDir && ShaderPrefixed(got, slug)
	if err != nil || (got != addon && !named && !prefixed) {
		return errors.Errorf("%s is outside the addon's directories; client content goes in %s/<kind>/%s/ or <asset dir>/%s/", name, ContentDir, addon, addon)
	}
	return nil
}

// layoutLimit is the memory Scripted may take to read a mod's layouts, more
// than all of the game's own need together.
const layoutLimit kv3.Limit = 64 << 20

// Scripted returns the first file of dist's client content that runs code in
// a player's game, or "" when none does. A script runs code, and so does a
// layout that loads a script, holds one inline or handles an event. A layout
// this package cannot read counts as running code, so a publishing service
// can hold scripted content for creators it trusts. All the layouts together
// may take layoutLimit of memory to read, and one past it counts as running
// code too.
func Scripted(dist fs.FS) (string, error) {
	var found string
	limit := layoutLimit
	err := fs.WalkDir(dist, ContentDir, func(name string, entry fs.DirEntry, err error) error {
		// A mod without client content has no directory.
		if name == ContentDir && errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil || entry.IsDir() {
			return err
		}

		// Judge each script and layout; other resources hold data.
		switch path.Ext(name) {
		case ".vjs_c", ".vts_c", ".js", ".ts":
			found = name
		case ".vxml_c":
			compiled, err := fs.ReadFile(dist, name)
			if err != nil {
				return err
			}
			if panorama.Scripted(compiled, &limit) {
				found = name
			}
		}
		if found != "" {
			return fs.SkipAll
		}
		return nil
	})
	return found, err
}
