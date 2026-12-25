package session

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"strconv"
	"path/filepath"
	"slices"
	"strings"
	"testing/fstest"

	"github.com/paralin/modlock/check"
	"github.com/paralin/modlock/devmount"
	"github.com/paralin/modlock/panorama"
	s2panorama "github.com/paralin/modlock/source2/panorama"
	"github.com/paralin/modlock/source2/vpk"
	"github.com/pkg/errors"
)

const (
	// newsLayout is the stock layout the package shadows. The game loads it
	// at startup inside the hideout HUD and keeps it for the whole process,
	// so a script it includes can draw over the HUD in every match.
	newsLayout = "panorama/layout/latest_news.xml"
	// bootScript loads the renderer's layout from the news layout.
	bootScript = "panorama/scripts/modlock/boot.js"
	// packageArchive is the package's own archive, which gameinfo.gi names.
	packageArchive = "pak01_dir.vpk"
)

// bridgeAttribute names the attribute of the renderer's panel that holds the
// relay page's URL, which the renderer reads before it loads the page.
const bridgeAttribute = "modlock_bridge"

// bootSource returns the boot script, which creates a pass-through panel in
// the news layout, gives it the relay page's URL bridge unless it is empty,
// and loads the renderer into it.
func bootSource(bridge string) string {
	var attribute string
	if bridge != "" {
		quoted, _ := json.Marshal(bridge)
		attribute = "  host.SetAttributeString('" + bridgeAttribute + "', " + string(quoted) + ")\n"
	}
	return `(function () {
  var host = $.CreatePanel('Panel', $.GetContextPanel(), 'ModlockUiHost')
  host.hittest = false
` + attribute + `  host.BLoadLayout('file://{resources}/layout/modlock/ui.xml', false, false)
})()
`
}

// Renderer is the built scripts that draw the mods' interfaces in the game.
type Renderer struct {
	// Script draws each mod's tree; it installs as scripts/modlock/ui.js.
	Script []byte
	// Layout is the library a mod's layout includes to read its data and
	// routes; it installs as scripts/modlock/layout.js.
	Layout []byte
}

// mount is a package mounted in a Deadlock installation for a session.
type mount struct {
	// dir is the package's directory, which gameinfo.gi names.
	dir string
	// gameDir is the Deadlock installation.
	gameDir string
	// held holds the mount live until Close.
	held io.Closer
	// carried is the SHA-256 of each content file the package carries, in
	// its archive or loose beside it.
	carried map[string][sha256.Size]byte
}

// mountRenderer mounts a package in the Deadlock installation at gameDir that
// draws the mods' interfaces in the player's game and carries each mod's
// content addon, and returns the mount, or nil when there is nothing to
// mount. renderer is the built renderer, or nil to leave the interfaces out;
// bridge is the URL of the relay page it reads the screen through, or empty
// for the renderer's default; and content is the mods' content addons. A map
// archive in content, maps/<map>.vpk, is written beside the package instead of
// into it, since the game opens each map as its own archive on the search
// path, as it does the stock maps.
// The renderer shadows the stock news layout, read from the installed game so
// it follows game updates, with one script added. The package outranks every
// other mounted package while the session runs, and the server and the game
// load it only when they start. The session holds the mount live until it
// unmounts, so another program clears the block only after a session that did
// not end cleanly, and the next session replaces such a block too. Each
// package goes in a directory named for its content, so a game still running
// from an earlier session keeps its package while the next session mounts a
// changed one.
func mountRenderer(gameDir string, renderer *Renderer, bridge string, content fstest.MapFS) (*mount, error) {
	// Build the package, named for its content, so a changed one goes beside
	// the one a running game holds open instead of over it.
	archives, err := packageArchives(gameDir, renderer, bridge, content)
	if err != nil || archives == nil {
		return nil, err
	}
	key := packageKey(archives)

	// Prune the packages no game holds and hold the mount live.
	if err := devmount.Prune(gameDir, key); err != nil {
		return nil, err
	}
	held, err := devmount.Hold(gameDir)
	if err != nil {
		return nil, err
	}

	// Write the package, then mount it, releasing the hold if either fails.
	dir := devmount.PackagePath(gameDir, key)
	err = writePackage(dir, archives)
	if err == nil {
		err = devmount.Mount(gameDir, key)
	}
	if err != nil {
		_ = held.Close()
		return nil, err
	}
	return &mount{dir: dir, gameDir: gameDir, held: held, carried: contentSums(content)}, nil
}

// packageArchives returns the package's files: pak01_dir.vpk holding the
// renderer and the mods' content, beside each map archive in content. It
// returns nil when there is nothing to mount.
func packageArchives(gameDir string, renderer *Renderer, bridge string, content fstest.MapFS) (fstest.MapFS, error) {
	// Compile the renderer, if any.
	files := fstest.MapFS{}
	if renderer != nil {
		compiled, err := rendererFiles(filepath.Join(gameDir, "game", "citadel"), renderer, bridge)
		if err != nil {
			return nil, err
		}
		maps.Copy(files, compiled)
	}

	// Set each map archive beside the package, and pack the rest of the
	// content over the renderer.
	archives := fstest.MapFS{}
	for name, file := range content {
		if isMapArchive(name) {
			archives[name] = file
		} else {
			files[name] = file
		}
	}
	if len(files) == 0 && len(archives) == 0 {
		return nil, nil
	}

	// Pack the package's archive.
	var archive bytes.Buffer
	if err := vpk.Write(&archive, files); err != nil {
		return nil, err
	}
	archives[packageArchive] = &fstest.MapFile{Data: archive.Bytes()}
	return archives, nil
}

// Add writes the files of content the package does not yet carry, or carries
// with other data, loose into its directory, where the server and the game
// read a file their archives lack. A rebuilt content addon takes a new name
// for changed content, so its files land at new paths a running game has not
// opened yet and loads when an interface or map first asks for them; a
// changed file at a path the archive already holds may stay shadowed by it.
func (m *mount) Add(content fstest.MapFS) error {
	// Find the files that changed.
	changed := fstest.MapFS{}
	sums := make(map[string][sha256.Size]byte)
	for name, file := range content {
		if sum := sha256.Sum256(file.Data); m.carried[name] != sum {
			changed[name], sums[name] = file, sum
		}
	}

	// Write them, then carry them.
	if err := writePackage(m.dir, changed); err != nil {
		return err
	}
	maps.Copy(m.carried, sums)
	return nil
}

// contentSums returns the SHA-256 of each file of content, by name.
func contentSums(content fstest.MapFS) map[string][sha256.Size]byte {
	sums := make(map[string][sha256.Size]byte, len(content))
	for name, file := range content {
		sums[name] = sha256.Sum256(file.Data)
	}
	return sums
}

// Close unmounts the package and releases the hold on the mount.
func (m *mount) Close() error {
	defer m.held.Close()
	return devmount.Unmount(m.gameDir)
}

// packageKey names a package for its files: the first 16 hex digits of a
// SHA-256 over each file's name and content in name order.
func packageKey(files fstest.MapFS) string {
	hash := sha256.New()
	for _, name := range slices.Sorted(maps.Keys(files)) {
		data := files[name].Data
		_ = binary.Write(hash, binary.LittleEndian, uint64(len(name)))
		hash.Write([]byte(name))
		_ = binary.Write(hash, binary.LittleEndian, uint64(len(data)))
		hash.Write(data)
	}
	return hex.EncodeToString(hash.Sum(nil))[:16]
}

// writePackage writes files into dir, skipping each one already there with
// the same content, as it is when an earlier session wrote the same package.
// It writes through a root at dir, so no name, however it reached here,
// writes outside the package.
func writePackage(dir string, files fstest.MapFS) error {
	// Open a root at the package directory.
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return errors.Wrap(err, "write the mods' package")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return errors.Wrap(err, "write the mods' package")
	}
	defer root.Close()

	// Write each file whose content changed.
	for name, file := range files {
		if current, err := root.ReadFile(name); err == nil && bytes.Equal(current, file.Data) {
			continue
		}
		if err := root.MkdirAll(path.Dir(name), 0o755); err != nil {
			return errors.Wrap(err, "write the mods' package")
		}
		if err := root.WriteFile(name, file.Data, 0o644); err != nil {
			return errors.Wrap(err, "write the mods' package")
		}
	}
	return nil
}

// isMapArchive reports whether name in a content addon is a map archive (a
// played map or a scene panel map) that must sit loose beside pak01_dir.vpk.
func isMapArchive(name string) bool {
	if path.Ext(name) != ".vpk" {
		return false
	}
	if path.Dir(name) == check.MapsDir {
		return true
	}
	_, _, ok := check.SceneMap(name)
	return ok
}

// rendererFiles compiles the renderer's files: the installed news layout
// with the boot script added, the boot script naming the relay page bridge,
// and the renderer's layout and scripts.
func rendererFiles(citadel string, renderer *Renderer, bridge string) (fstest.MapFS, error) {
	// Read the game's news layout from its stock package.
	stock, err := vpk.OpenArchive(filepath.Join(citadel, packageArchive))
	if err != nil {
		return nil, err
	}
	compiled, err := stock.ReadFile(strings.TrimSuffix(newsLayout, ".xml") + ".vxml_c")
	if err != nil {
		return nil, errors.Wrap(err, "read the game's news layout")
	}

	// Decompile the news layout and add the boot script to it.
	news, err := s2panorama.Decompile(compiled)
	if err != nil {
		return nil, errors.Wrap(err, "read the game's news layout")
	}
	news, err = withScript(news, "file://{resources}/scripts/modlock/boot.js")
	if err != nil {
		return nil, err
	}

	// Compile the renderer's files against the stock package.
	return s2panorama.CompileTree("modlock_dev", fstest.MapFS{
		newsLayout:                           {Data: []byte(news)},
		bootScript:                           {Data: []byte(bootSource(bridge))},
		"panorama/layout/modlock/ui.xml":     {Data: panorama.Layout},
		"panorama/scripts/modlock/ui.js":     {Data: renderer.Script},
		"panorama/scripts/modlock/layout.js": {Data: renderer.Layout},
	}, stock.ReadFile)
}

// ReadContent returns the content addons of the mods built at mods: their
// compiled Panorama content and assets, each already under its addon's name,
// and the archive of each map a mod ships, as maps/<map>.vpk. It refuses a
// file check.ContentName refuses, as a guest does, so a mod that would fail
// on a guest fails on its host first.
func ReadContent(mods []string) (fstest.MapFS, error) {
	files := fstest.MapFS{}
	for _, mod := range mods {
		if err := addContent(files, mod); err != nil {
			return nil, err
		}
	}
	for name := range files {
		if _, err := check.ContentName(name); err != nil {
			return nil, errors.Wrap(err, "read the mod's content")
		}
	}
	return files, nil
}

// ContentStamp identifies the files ReadContent would read of the mods built at
// mods, by name, size and time, without reading them. A new build changes it.
func ContentStamp(mods []string) (string, error) {
	var stamp strings.Builder
	for _, dir := range mods {
		// Describe each of the mod's files.
		built := os.DirFS(dir)
		names, err := contentNames(built)
		if err != nil {
			return "", err
		}
		for _, name := range names {
			info, err := fs.Stat(built, name)
			if err != nil {
				return "", errors.Wrap(err, "read the mod's content")
			}
			stamp.WriteString(strconv.Quote(name) + " " + strconv.FormatInt(info.Size(), 10) + " " +
				strconv.FormatInt(info.ModTime().UnixNano(), 10) + "\n")
		}
		stamp.WriteString("\n")
	}
	return stamp.String(), nil
}

// addContent adds the content addon of the mod built at dir to files.
func addContent(files fstest.MapFS, dir string) error {
	built := os.DirFS(dir)
	names, err := contentNames(built)
	if err != nil {
		return err
	}
	for _, name := range names {
		data, err := fs.ReadFile(built, name)
		if err != nil {
			return errors.Wrap(err, "read the mod's content")
		}
		files[name] = &fstest.MapFile{Data: data, Mode: 0o644}
	}
	return nil
}

// contentNames lists the files of the built mod's content addon and its map
// archives.
func contentNames(built fs.FS) ([]string, error) {
	// Walk each addon directory the mod built, listing its regular files.
	var names []string
	for _, kind := range check.AddonDirs() {
		err := fs.WalkDir(built, kind, func(name string, entry fs.DirEntry, err error) error {
			// Skip a missing addon directory, anything but a regular file,
			// and the played map's files, which the archives below cover.
			switch {
			case name == kind && errors.Is(err, fs.ErrNotExist):
				return nil
			case err != nil || !entry.Type().IsRegular() || check.MapArchive(name):
				return err
			}
			names = append(names, name)
			return nil
		})
		if err != nil {
			return nil, errors.Wrap(err, "read the mod's content")
		}
	}

	// Add the archive of each map the mod ships.
	archives, _ := fs.Glob(built, path.Join(check.MapsDir, "*.vpk"))
	return append(names, archives...), nil
}

// withScript adds an include of the script at src to a layout's scripts.
func withScript(layout, src string) (string, error) {
	include := `<include src="` + src + `" />`
	switch {
	case strings.Contains(layout, "<scripts>"):
		return strings.Replace(layout, "<scripts>", "<scripts>\n"+include, 1), nil
	case strings.Contains(layout, "<root>"):
		return strings.Replace(layout, "<root>", "<root>\n<scripts>"+include+"</scripts>", 1), nil
	default:
		return "", errors.New("the game's news layout has no root to add the renderer to")
	}
}
