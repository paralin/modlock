"""heroes finds a released hero by the name a mod or a player uses for it."""

from dataclasses import dataclass

from .hero_table import ROWS


@dataclass(frozen=True, slots=True)
class Hero:
    """Hero is one released hero."""

    # name is the game's name for the hero, such as "hero_atlas".
    name: str
    # id is the hero's fixed id, as Pawn.hero reports it.
    id: int
    # title is the name players read, such as "Abrams".
    title: str
    # portrait is the hero's small stock portrait, as an image's src.
    portrait: str


# HEROES are the released heroes, by title.
HEROES: tuple[Hero, ...] = tuple(Hero(*row) for row in ROWS)


def _plain(text: str, keep: str = "") -> str:
    """_plain reduces text to its lowercase ASCII letters and digits, and the
    characters in keep."""
    return "".join(c for c in text.lower() if c.isascii() and c.isalnum() or c in keep)


# _BY_NAME holds each released hero under every name hero_named accepts,
# reduced as _plain reduces them. Game names go in last, so a title that
# equals another hero's game name could never take it.
_BY_NAME = {
    **{_plain(hero.title): hero for hero in HEROES},
    **{hero.name.removeprefix("hero_"): hero for hero in HEROES},
    **{hero.name: hero for hero in HEROES},
}


def hero_named(name: str) -> Hero | None:
    """hero_named returns the released hero that name names exactly: its game
    name, such as "hero_nano", that name without "hero_", such as "nano", or
    its title in any case, with or without spaces and punctuation, such as
    "Calico" or "ladygeist". Unlike find_hero it matches no part of a name, so
    a misspelled name finds no hero rather than another one."""
    return _BY_NAME.get(_plain(name, "_"))


def find_hero(typed: str) -> Hero | None:
    """find_hero matches what a player typed, such as "geist", "Lady Geist" or
    "hero_ghost", to a hero: an exact game name or title first, then the first
    title that starts with or contains it."""
    # Reduce what was typed to letters, digits and underscores.
    key = _plain(typed, "_")
    if key == "":
        return None

    # Compare it with each name and plain title.
    for hero in HEROES:
        if hero.name == key or _plain(hero.title) == key:
            return hero
    for hero in HEROES:
        if _plain(hero.title).startswith(key):
            return hero
    for hero in HEROES:
        if key in _plain(hero.title):
            return hero
    return None
