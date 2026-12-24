package devtools

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/paralin/modlock/mcp"
	"github.com/paralin/modlock/source2/kv3"
	"github.com/paralin/modlock/source2/panorama"
	"github.com/paralin/modlock/source2/resource"
	"github.com/paralin/modlock/source2/vpk"
	"github.com/pkg/errors"
)

// gameArchive names the installed game's own archive in a call.
const gameArchive = "game"

// maxSource is the most of a file's text a result carries.
const maxSource = 256 << 10

// defaultListed is how many lines vpk_list returns by default.
const defaultListed = 200

// defaultJSON is how many bytes of JSON kv3_read returns by default.
const defaultJSON = 64 << 10

// registerAssets adds the tools that read the game's files. They need neither
// a server nor a client.
func (t *Tools) registerAssets(server *mcp.Server) {
	mcp.AddTool(server, mcp.Tool{
		Name: "vpk_list", Title: "List game files", ReadOnly: true,
		Description: "List what a Valve archive holds. By default it lists one directory of the installed game's own archive, with the " +
			"number of files under each directory. With contains, it searches every path under that directory.",
	}, t.vpkList)
	mcp.AddTool(server, mcp.Tool{
		Name: "kv3_read", Title: "Read KeyValues3", ReadOnly: true,
		Description: "Read the KeyValues3 data of a compiled resource as JSON, such as scripts/heroes.vdata_c or a .vmdl_c. Data too " +
			"large to return comes back as an outline of its members, to read further with path.",
	}, t.kv3Read)
	mcp.AddTool(server, mcp.Tool{
		Name: "panorama_decompile", Title: "Decompile Panorama file", ReadOnly: true,
		Description: "Return the source of a compiled Panorama file: XML for a layout (.vxml_c), CSS for a style sheet (.vcss_c), or " +
			"JavaScript for a script (.vjs_c).",
	}, t.panoramaDecompile)
	mcp.AddTool(server, mcp.Tool{
		Name: "studio_render", Title: "Render model or map",
		Description: "Draw models from the installed game with a transparent background, or a map from cameras inside it, without " +
			"running the game. Returns the pictures, or saves them as PNG files when given a directory. Needs Chromium or " +
			"Chrome. A model takes seconds; a large map can take minutes and needs a GPU.",
	}, t.studioRender)
}

// archivePath returns the file of the archive a call names.
func (t *Tools) archivePath(name string) (string, error) {
	if name != gameArchive {
		return name, nil
	}
	dir, err := t.config.Game()
	if err != nil {
		return "", errors.Wrap(err, "find the installed game")
	}
	return filepath.Join(dir, "pak01_dir.vpk"), nil
}

// archives keeps the archive the tools read last, since the game's lists far
// more files than a call reads.
type archives struct {
	// mu guards the fields below.
	mu sync.Mutex
	// path is the file the archive was read from.
	path string
	// size was the file's size then.
	size int64
	// modified was when the file changed last.
	modified time.Time
	// archive is what the file held, or nil before the first.
	archive *vpk.Archive
}

// open returns the archive at path, reading it again only when the file
// changed or another was opened since.
func (a *archives) open(path string) (*vpk.Archive, error) {
	// Keep the archive while its file is the same.
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.archive != nil && a.path == path && a.size == info.Size() && a.modified.Equal(info.ModTime()) {
		return a.archive, nil
	}

	// Read the file.
	archive, err := vpk.OpenArchive(path)
	if err != nil {
		return nil, err
	}
	a.path, a.size, a.modified, a.archive = path, info.Size(), info.ModTime(), archive
	return archive, nil
}

// readAsset reads a file from inside an archive, or from disk without one.
func (t *Tools) readAsset(file, archive string) ([]byte, error) {
	// Without an archive the file is on disk.
	if archive == "" {
		return os.ReadFile(file)
	}

	// Read it from the archive.
	path, err := t.archivePath(archive)
	if err != nil {
		return nil, err
	}
	opened, err := t.archives.open(path)
	if err != nil {
		return nil, err
	}
	return opened.ReadFile(file)
}

// vpkArgs are vpk_list's arguments.
type vpkArgs struct {
	// Archive is the archive's file, or empty or gameArchive for the game's
	// own.
	Archive string `json:"archive,omitempty" doc:"The archive's file, or game for the installed game's own, which is the default. A map is an archive of its own, in the maps directory beside it."`
	// Path is the directory inside the archive, or empty for the root.
	Path string `json:"path,omitempty" doc:"The directory inside the archive, such as panorama/layout. Default: the root."`
	// Contains is text to search every path under Path for, or empty.
	Contains string `json:"contains,omitempty" doc:"List every file under path whose path holds this text."`
	// Limit is the most lines to return, or zero for defaultListed.
	Limit int `json:"limit,omitempty" min:"1" max:"5000" doc:"The most lines to return. Default: 200."`
}

// vpkList lists an archive's directory, or the files a search finds.
func (t *Tools) vpkList(_ context.Context, args vpkArgs) (*mcp.Result, error) {
	// Open the archive.
	path, err := t.archivePath(cmp.Or(args.Archive, gameArchive))
	if err != nil {
		return nil, err
	}
	archive, err := t.archives.open(path)
	if err != nil {
		return nil, err
	}

	// List what is there, up to the limit.
	lines := listing(archive, strings.Trim(strings.ToLower(filepath.ToSlash(args.Path)), "/"), strings.ToLower(filepath.ToSlash(args.Contains)))
	if len(lines) == 0 {
		return nil, errors.Errorf("%s holds no such files", path)
	}
	limit := cmp.Or(args.Limit, defaultListed)
	if left := len(lines) - limit; left > 0 {
		lines = append(lines[:limit], fmt.Sprintf("(%d more; narrow it with path or contains, or raise limit)", left))
	}
	return mcp.Text(path + "\n" + strings.Join(lines, "\n")), nil
}

// listing describes the directories and then the files in the directory under,
// one line each. With contains, it describes every file below under whose path
// holds that text instead.
func listing(archive *vpk.Archive, under, contains string) []string {
	// Keep the files under the directory, counting those in each one inside
	// it unless this is a search.
	directories := map[string]int{}
	var files []string
	for _, name := range archive.Names() {
		rest := name
		if under != "" && name != under {
			var inside bool
			if rest, inside = strings.CutPrefix(name, under+"/"); !inside {
				continue
			}
		}
		directory, _, nested := strings.Cut(rest, "/")
		switch {
		case !strings.Contains(name, contains):
		case contains == "" && nested && name != under:
			directories[strings.TrimPrefix(under+"/"+directory, "/")]++
		default:
			size, _ := archive.Size(name)
			files = append(files, fmt.Sprintf("%10d  %s", size, name))
		}
	}

	// Print the directories, then the files.
	var lines []string
	for _, name := range slices.Sorted(maps.Keys(directories)) {
		lines = append(lines, fmt.Sprintf("%10s  %s/", strconv.Itoa(directories[name])+" files", name))
	}
	return append(lines, files...)
}

// assetArgs name a compiled file.
type assetArgs struct {
	// File is the path in the archive, or on disk without one.
	File string `json:"file" doc:"The file: a path inside the archive when one is given, or else on disk."`
	// Archive is the archive's file, gameArchive, or empty.
	Archive string `json:"archive,omitempty" doc:"The archive to read it from, or game for the installed game's own."`
}

// kv3Args are kv3_read's arguments.
type kv3Args struct {
	// File is the path in the archive, or on disk without one.
	File string `json:"file" doc:"The file: a path inside the archive when one is given, or else on disk."`
	// Archive is the archive's file, gameArchive, or empty.
	Archive string `json:"archive,omitempty" doc:"The archive to read it from, or game for the installed game's own."`
	// Block is the block to read, or empty for the first that holds KeyValues3.
	Block string `json:"block,omitempty" doc:"The resource's block to read, such as DATA or RED2. Default: the first that holds KeyValues3."`
	// Path leads to the member to read by names and list positions.
	Path []string `json:"path,omitempty" doc:"The member to read, as the names and list positions that lead to it, such as [\"hero_inferno\", \"m_mapStartingStats\"]."`
	// MaxBytes is the most JSON to return, or zero for defaultJSON.
	MaxBytes int `json:"max_bytes,omitempty" min:"1" max:"1048576" doc:"The most JSON to return before an outline takes its place. Default: 65536."`
}

// kv3Read reads a resource's KeyValues3.
func (t *Tools) kv3Read(_ context.Context, args kv3Args) (*mcp.Result, error) {
	// Decode the block, naming those there are when it does not read.
	data, err := t.readAsset(args.File, args.Archive)
	if err != nil {
		return nil, err
	}
	value, err := kv3.DecodeResource(data, args.Block)
	if err != nil {
		if blocks, readErr := resource.Read(data); readErr == nil {
			tags := make([]string, len(blocks))
			for i, block := range blocks {
				tags[i] = block.Tag
			}
			err = errors.Wrap(err, "of the blocks "+strings.Join(tags, ", "))
		}
		return nil, err
	}

	// Walk to the member asked for.
	for i, step := range args.Path {
		if value, err = member(value, step); err != nil {
			return nil, errors.Wrap(err, strings.Join(args.Path[:i+1], " > "))
		}
	}

	// Return it, or its outline when it is large.
	var text bytes.Buffer
	encoder := json.NewEncoder(&text)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, errors.Wrap(err, "encode the data as JSON")
	}
	limit := cmp.Or(args.MaxBytes, defaultJSON)
	if text.Len() <= limit {
		return mcp.Text(strings.TrimSpace(text.String())), nil
	}
	return mcp.Text(fmt.Sprintf("%d bytes of JSON; read a member with path:\n%s", text.Len(), outline(value, limit))), nil
}

// member returns one member of a map by name, or of a list by position.
func member(value any, step string) (any, error) {
	switch value := value.(type) {
	case map[string]any:
		if found, ok := value[step]; ok {
			return found, nil
		}
		return nil, errors.New("there is no such member")
	case []any:
		if at, err := strconv.Atoi(step); err == nil && at >= 0 && at < len(value) {
			return value[at], nil
		}
		return nil, errors.Errorf("the list has %d items, counted from 0", len(value))
	default:
		return nil, errors.New("the value has no members")
	}
}

// outline describes each member of value on a line of its own, up to limit
// bytes, and at least one.
func outline(value any, limit int) string {
	// List the members in order.
	var lines []string
	switch value := value.(type) {
	case map[string]any:
		for _, name := range slices.Sorted(maps.Keys(value)) {
			lines = append(lines, name+": "+summary(value[name]))
		}
	case []any:
		for i, item := range value {
			lines = append(lines, strconv.Itoa(i)+": "+summary(item))
		}
	default:
		return summary(value)
	}

	// Stop at the limit.
	size := 0
	for i, line := range lines {
		if size += len(line) + 1; size > limit && i > 0 {
			return strings.Join(append(lines[:i], fmt.Sprintf("(%d more)", len(lines)-i)), "\n")
		}
	}
	return strings.Join(lines, "\n")
}

// summary describes a value in a few words.
func summary(value any) string {
	// Count what a value with members holds.
	switch value := value.(type) {
	case map[string]any:
		return fmt.Sprintf("map of %d", len(value))
	case []any:
		return fmt.Sprintf("list of %d", len(value))
	case kv3.Blob:
		return fmt.Sprintf("%d bytes", value.Size)
	}

	// Print any other, cut short.
	text := fmt.Sprintf("%v", value)
	if runes := []rune(text); len(runes) > 80 {
		text = string(runes[:80]) + "..."
	}
	return text
}

// panoramaDecompile returns a compiled Panorama file's source.
func (t *Tools) panoramaDecompile(_ context.Context, args assetArgs) (*mcp.Result, error) {
	// Decompile it.
	data, err := t.readAsset(args.File, args.Archive)
	if err != nil {
		return nil, err
	}
	source, err := panorama.DecompileFile(args.File, data)
	if err != nil {
		return nil, err
	}

	// Return as much as a result takes.
	if len(source) > maxSource {
		return mcp.Text(string(source[:maxSource])).AddText(fmt.Sprintf(
			"the source is %d bytes, and this is the first %d; write all of it with modlock panorama decompile", len(source), maxSource)), nil
	}
	return mcp.Text(string(source)), nil
}
