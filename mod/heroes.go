package mod

import "strings"

// Hero is one released hero: its game name, such as "hero_atlas", the title
// players read and its fixed id.
type Hero struct {
	// Name is the game's name for the hero, as SelectHero takes it.
	Name string
	// ID is the hero's fixed id, as Pawn.Hero reports it.
	ID uint32
	// Title is the hero's name as players read it.
	Title string
	// Portrait is the hero's small stock portrait, as an image's src.
	Portrait string
}

// heroesByName holds each released hero under every name HeroNamed accepts,
// reduced as plain reduces them. Game names go in last, so a title that
// equals another hero's game name could never take it.
var heroesByName = indexHeroes()

// HeroNamed returns the released hero that name names exactly: its game name,
// such as "hero_nano", that name without "hero_", such as "nano", or its
// title in any case, with or without spaces and punctuation, such as "Calico"
// or "ladygeist".
// Unlike FindHero it matches no part of a name, so a misspelled name finds no
// hero rather than another one.
// Returns false when name names no released hero.
func HeroNamed(name string) (Hero, bool) {
	hero, ok := heroesByName[plain(name, true)]
	return hero, ok
}

// FindHero matches what a player typed, such as "geist", "Lady Geist" or
// "hero_ghost", to a hero: an exact game name or title first, then the first
// title that starts with or contains it.
func FindHero(typed string) (Hero, bool) {
	// Reduce what was typed to letters, digits and underscores.
	key := plain(typed, true)
	if key == "" {
		return Hero{}, false
	}

	// Compare it with each name and plain title, the closest match first.
	matches := []func(hero Hero, title string) bool{
		func(hero Hero, title string) bool { return hero.Name == key || title == key },
		func(_ Hero, title string) bool { return strings.HasPrefix(title, key) },
		func(_ Hero, title string) bool { return strings.Contains(title, key) },
	}
	for _, match := range matches {
		for _, hero := range Heroes {
			if match(hero, plain(hero.Title, false)) {
				return hero, true
			}
		}
	}
	return Hero{}, false
}

// plain reduces text to its lowercase ASCII letters and digits, and its
// underscores when underscores is true.
func plain(text string, underscores bool) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_' && underscores:
			return r
		}
		return -1
	}, strings.ToLower(text))
}

// heroName returns the game's name for the hero name names, as HeroNamed
// finds it, or name itself when it names no released hero, so the host's
// error still reports it. Every generated call that takes a hero resolves it
// through heroName.
func heroName(name string) string {
	if hero, ok := HeroNamed(name); ok {
		return hero.Name
	}
	return name
}

// indexHeroes returns Heroes by each name HeroNamed accepts: plain title, game
// name without its prefix, then game name, each later one taking precedence.
func indexHeroes() map[string]Hero {
	byName := make(map[string]Hero, 3*len(Heroes))
	for _, hero := range Heroes {
		byName[plain(hero.Title, false)] = hero
	}
	for _, hero := range Heroes {
		byName[strings.TrimPrefix(hero.Name, "hero_")] = hero
		byName[hero.Name] = hero
	}
	return byName
}
