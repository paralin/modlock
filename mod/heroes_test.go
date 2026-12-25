package mod

import "testing"

// TestHeroNamed finds a hero by its game name or whole title, and never by a
// part of one.
func TestHeroNamed(t *testing.T) {
	for name, want := range map[string]string{
		"hero_nano":   "hero_nano",
		"nano":        "hero_nano",
		"Calico":      "hero_nano",
		"ladygeist":   "hero_ghost",
		"Lady Geist":  "hero_ghost",
		"Mo & Krill":  "hero_krill",
		"geist":       "",
		"hero_nobody": "",
		"":            "",
	} {
		hero, ok := HeroNamed(name)
		if hero.Name != want || ok != (want != "") {
			t.Errorf("HeroNamed(%q) = %q, %v, want %q", name, hero.Name, ok, want)
		}
	}
	if heroName("Calico") != "hero_nano" || heroName("hero_nobody") != "hero_nobody" {
		t.Error("a call names a hero as the game does, and passes on a name it does not know")
	}
}

// TestFindHero takes what a player types, the closest match first.
func TestFindHero(t *testing.T) {
	for typed, want := range map[string]string{
		"hero_ghost": "hero_ghost",
		"MIRAGE":     "hero_mirage",
		"mi":         "hero_vampirebat",
		"geist":      "hero_ghost",
		"nobody":     "",
		" ?! ":       "",
	} {
		if hero, ok := FindHero(typed); hero.Name != want || ok != (want != "") {
			t.Errorf("FindHero(%q) = %q, %v, want %q", typed, hero.Name, ok, want)
		}
	}
}

// TestHeroes lists each hero once, under a name and an id of its own.
func TestHeroes(t *testing.T) {
	names, ids := map[string]bool{}, map[uint32]bool{}
	for _, hero := range Heroes {
		if names[hero.Name] || ids[hero.ID] || hero.ID == 0 || hero.Portrait == "" {
			t.Errorf("%+v repeats another hero or lacks a part", hero)
		}
		names[hero.Name], ids[hero.ID] = true, true
	}
}
