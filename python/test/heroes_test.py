"""heroes_test checks how the library matches a hero's name."""

import unittest

import bridge  # noqa: F401
from modlock.heroes import HEROES, find_hero, hero_named


class HeroesTest(unittest.TestCase):
    """HeroesTest finds heroes by exact and typed names."""

    def test_named(self) -> None:
        """A whole name in any spelling finds its hero, and a part finds
        none."""
        for hero in HEROES:
            for name in (hero.name, hero.name.removeprefix("hero_"), hero.title, hero.title.upper()):
                self.assertIs(hero_named(name), hero)
        self.assertIsNone(hero_named("geist"))

    def test_typed(self) -> None:
        """A typed part finds the first title that starts with or holds
        it."""
        for typed, title in (("geist", "Lady Geist"), ("vi", "Victor"), ("hero_nano", "Calico"), ("mo & k", "Mo & Krill")):
            hero = find_hero(typed)
            self.assertEqual(hero and hero.title, title)
        self.assertIsNone(find_hero("!?"))


if __name__ == "__main__":
    unittest.main()
