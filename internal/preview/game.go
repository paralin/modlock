package preview

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/paralin/modlock/session"
	"github.com/paralin/modlock/source2/kv3"
	"github.com/paralin/modlock/source2/vpk"
	"github.com/pkg/errors"
)

// errNoGame says that this computer has no Deadlock install to read.
var errNoGame = errors.New("Deadlock is not installed on this computer")

// game reads what the page draws with from the local Deadlock install: the
// images and style sheets in its archive, the pictures each hero uses and its
// English text. The files stay on this computer: each is read when the page
// asks for it, and nothing is copied.
type game struct {
	// read returns a file from the game's archive by its path.
	read func(name string) ([]byte, error)
	// heroes returns each hero by its id, read once.
	heroes func() map[int64]hero
	// text returns the game's English text by its lowercase token, read once.
	text func() map[string]string
}

// hero is what the page shows of one of the game's heroes.
type hero struct {
	// token is the localization token of the hero's name, such as hero_haze.
	token string
	// pictures holds the path of the hero's image in each look.
	pictures map[string]string
}

// installDir returns the game/citadel directory of the local install, or empty
// when there is none.
func installDir() string {
	// DEADLOCK_DIR names an install without Steam; otherwise Steam's
	// libraries hold it.
	steam, _ := session.FindSteam()
	if steam == nil {
		steam = &session.Steam{}
	}
	dir, err := steam.Deadlock()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "game", "citadel")
}

// newGame returns the files of the install whose game/citadel directory is
// dir, or of none when dir is empty.
func newGame(dir string) *game {
	// Without an install, every read says so.
	if dir == "" {
		return gameOf(func(string) ([]byte, error) { return nil, errNoGame }, nil)
	}

	// Open the archive at the first read.
	archive := sync.OnceValues(func() (*vpk.Archive, error) {
		return vpk.OpenArchive(filepath.Join(dir, "pak01_dir.vpk"))
	})
	return gameOf(func(name string) ([]byte, error) {
		opened, err := archive()
		if err != nil {
			return nil, err
		}
		return opened.ReadFile(name)
	}, os.DirFS(dir))
}

// gameOf returns the game whose archive read reads and whose loose files are in
// loose, which may be nil.
func gameOf(read func(name string) ([]byte, error), loose fs.FS) *game {
	return &game{
		read: read,
		heroes: sync.OnceValue(func() map[int64]hero {
			data, err := read("scripts/heroes.vdata_c")
			if err != nil {
				return nil
			}
			return readHeroes(data)
		}),
		text: sync.OnceValue(func() map[string]string { return englishText(loose) }),
	}
}

// heroLooks names the field of a hero's data that holds its picture for each
// heroimagestyle.
var heroLooks = map[string]string{
	"small":        "m_strIconImageSmall",
	"icon":         "m_strMinimapImage",
	"top_bar":      "m_strMinimapImage",
	"hero_card":    "m_strIconHeroCard",
	"vertical":     "m_strTopBarVertical",
	"minimap_icon": "m_strMinimapImage",
}

// readHeroes returns each hero of the compiled heroes.vdata by its id.
func readHeroes(compiled []byte) map[int64]hero {
	// Read the table of heroes.
	value, err := kv3.DecodeResource(compiled, "DATA")
	if err != nil {
		return nil
	}
	table, _ := value.(map[string]any)
	heroes := make(map[int64]hero, len(table))
	for name, each := range table {
		// A hero without an id is a template for others.
		data, _ := each.(map[string]any)
		id, ok := data["m_HeroID"].(int64)
		if !ok {
			continue
		}

		// Keep the looks it has a picture for.
		pictures := make(map[string]string, len(heroLooks))
		for look, field := range heroLooks {
			if picture, _ := data[field].(string); picture != "" {
				pictures[look] = picture
			}
		}
		heroes[id] = hero{token: strings.ToLower(name), pictures: pictures}
	}
	return heroes
}

// textLine matches one token and its text in a localization file. A token
// may carry a condition or an argument list after a colon, which the page
// leaves off.
var textLine = regexp.MustCompile(`(?m)^\s*"([^"\s]+)"\s+"((?:[^"\\]|\\.)*)"`)

// englishText returns the text of every English localization file under
// resource/localization in loose, by its lowercase token, since the game
// ignores a token's case.
func englishText(loose fs.FS) map[string]string {
	if loose == nil {
		return nil
	}
	text := make(map[string]string)
	files, _ := fs.Glob(loose, "resource/localization/*/*_english.txt")
	for _, name := range files {
		data, err := fs.ReadFile(loose, name)
		if err != nil {
			continue
		}
		for _, line := range textLine.FindAllSubmatch(data, -1) {
			token, _, _ := strings.Cut(string(line[1]), ":")
			text[strings.ToLower(token)] = unescape(string(line[2]))
		}
	}
	return text
}

// unescape reads the escapes of a localization file's string.
func unescape(text string) string {
	return strings.NewReplacer(`\n`, "\n", `\t`, "\t", `\"`, `"`, `\\`, `\`).Replace(text)
}

// heroPicture returns the image path of the hero with id, written as text, in
// a look, or empty.
func (g *game) heroPicture(id, look string) string {
	number, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return ""
	}
	return g.heroes()[number].pictures[look]
}

// heroName returns the English name of the hero with id, written as text, or
// empty.
func (g *game) heroName(id string) string {
	number, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return ""
	}
	return g.text()[g.heroes()[number].token]
}
