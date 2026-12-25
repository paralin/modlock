"""ui shows each player an interface built from elements. Each element is a
call that takes its props by keyword, and an element that holds others takes
them in square brackets:

    from modlock.ui import button, label, panel, show

    show(player, panel(style={"flow": "down", "horizontal_align": "center", "margin": (80, 0, 0, 0)})[
        label(style={"font_size": 32, "bold": True})[f"Round {round}"],
        button(on_press=ready)["Ready"],
    ])

The player's game draws each element with a stock panel, so no mod code runs
there. show sends only the elements that changed since the last call for that
player, so a mod may call it whenever its state changes, or every frame.

Every element takes a style and a hover style, which the game draws while the
pointer is over it and animates to when the style has a transition. A tooltip
and a hover sound show and play on the same hover; a button plays its sound
when pressed. A hero element shows one of the game's pictures of a hero, such
as hero(hero=pawn.hero, look="small").

An element's enter style is where its panel starts when it first shows, and
its exit style where it goes as it leaves; its transition eases each way, so
panel(style={"opacity": 1, "transition": 0.2}, enter={"opacity": 0}) fades in.
A cycle swings an element to another style and back while it shows, as a
pulse or a blink.

Inputs take a value from the player and call on_change with the player and the
value the host checked: entry a line of text, slider a number in its range,
toggle on or off, and dropdown the index of an option. A range is a track with
several named handles, such as a minimum, a favored value and a maximum; its
on_change runs with every value as the player lets go of a handle, its on_hold
with each grab, release and cancellation by the handle's name, and its
on_move with every value while the player drags, at most ten times a second.
The value the mod draws is the truth; the player's edit shows until the mod's next value for that
input differs from its last.

A label with a token shows the game's own text in the player's language, such
as label(token="#Citadel_HeroName_Haze"), and an avatar shows a player's Steam
picture: avatar(steam_id=connection.steam_id).

A layout element loads a layout from the mod's content addon, such as
layout(src="shop.xml", data=stock). Its script runs in the player's game, so
only a host that has reviewed the mod's content loads it; elsewhere it draws
nothing. The script includes the Panorama library scripts/modlock/layout.js
and reads data with Modlock.data.

A component is a plain function that returns elements. One decorated with
component takes its children in square brackets as an element does.

route sends a player a named JSON value that every layout of the mod reads
with Modlock.route, wherever it sits in the tree. toast shows a player a short
notice at the lower left, which fades after a few seconds. hide_hud hides parts
of the game's own HUD from a player until the mod lists them no more, hides
the player's interface, or stops; Modlock gives them back on its own when the
player leaves. ui_sound plays one of the game's sound events in one player's
game alone. sheet adds a style sheet from the mod's content addon to every
interface the mod shows, and an element's class_ names the sheet's classes."""

# The library's modules share private names, as do this module's classes.
# pyright: reportPrivateUsage=false

import json
import re
from collections.abc import Callable, Iterable, Mapping, Sequence
from dataclasses import dataclass, field
from typing import (
    Any,
    Concatenate,
    Literal,
    NewType,
    NotRequired,
    Required,
    TypedDict,
    Unpack,
)

from . import (
    _SCHEMA,
    HEROES,
    ActionPhase,
    Bounds,
    GameAction,
    Overlay,
    Player,
    PlayerReturnedEvent,
    RangeEvent,
    UiPlacementEvent,
    UiWindowEvent,
    Wheel,
    Connection,
    _call,
    _serve_ui,
    _watch_players,
    _UiHandlers,
    on_player_return,
    players,
    read_field,
    wire,
)
from .rules import is_route_name, is_sheet_path


# Percent is a length in percent of the parent, as pct makes it.
Percent = NewType("Percent", str)


def pct(value: float) -> Percent:
    """pct returns value percent of the parent as a length, such as pct(50)."""
    return Percent(f"{_js_text(value)}%")


# Length is a size: pixels, a percent of the parent from pct, "fit" to size
# to the children, or "fill" to share the space left in the parent's flow.
type Length = float | Percent | Literal["fit", "fill"]


# Edges are distances in pixels: one for every side, (vertical, horizontal),
# or (top, right, bottom, left).
type Edges = float | tuple[float, float] | tuple[float, float, float, float]


class Gradient(TypedDict, total=False):
    """Gradient blends colors across an element in place of its background.
    The colors run down by default; at places each color from 0 to 1, spaced
    evenly when unset."""

    shape: Literal["down", "right", "up", "left", "radial"]
    colors: Required[Sequence[str]]
    at: Sequence[float]


class AbilityTip(TypedDict):
    """AbilityTip is the game's own window for an ability, in the player's
    language: name is the ability's class name, such as "ability_bebop_hook",
    and player is whose hero the window reads its numbers from, a hero that
    stands on the map, such as a bot that plays it."""

    name: str
    player: Player


class ListRow(TypedDict):
    """ListRow is one row of a list: its key, 1 to 64 bytes, the rank and
    sort text that order the rows, least rank first, then by key, and the
    fields its template's "{field}" names show, at most
    sixteen, each named by letters, digits and '_'."""

    key: str
    rank: NotRequired[float]
    sort: NotRequired[str]
    fields: NotRequired[Mapping[str, str]]


class Element:
    """Element is one element of an interface. A component's element is a
    fragment, which draws what the component returned."""

    __slots__ = ("_kind", "_props", "_key", "_children", "_render")

    def __init__(
        self,
        kind: str,
        props: Mapping[str, Any],
        children: "Child" = None,
        render: Callable[["Child"], "Child"] | None = None,
    ) -> None:
        key = props.get("key")
        self._kind = kind
        self._props = props
        self._key = None if key is None else _js_text(key)
        self._children: Child = _freeze(children)
        self._render = render

    def __repr__(self) -> str:
        return f"<{self._kind} {dict(self._props)!r} {self._children!r}>"


class Parent(Element):
    """Parent is an element that holds others, given in square brackets:
    panel()[label()["Hi"], "there"]."""

    __slots__ = ()

    def __getitem__(self, children: "Child") -> "Parent":
        return Parent(self._kind, self._props, children, self._render)


# Child is anything an element may hold. Text and numbers become labels;
# None and booleans draw nothing, so a condition can stand in a list.
type Child = Element | str | int | float | bool | None | Iterable[Child]


def _freeze(child: Child) -> Child:
    """_freeze turns every iterable in child into a tuple, so a generator lays
    out again on each draw."""
    if child is None or isinstance(child, (Element, str, int, float, bool)):
        return child
    return tuple(_freeze(item) for item in child)


def fragment(key: str | int | None = None) -> Parent:
    """fragment groups its children without a panel of its own; key names it
    in a list."""
    return Parent(_FRAGMENT, {} if key is None else {"key": key})


def component[**P](render: Callable[Concatenate[Child, P], Child]) -> Callable[P, Parent]:
    """component makes render, which takes the children first and its own
    props after, an element that takes its children in square brackets:

        @ui.component
        def card(children: ui.Child, *, title: str) -> ui.Child:
            return ui.panel()[ui.label()[title], children]

        card(title="Shop")[ui.button(on_press=buy)["Buy"]]"""

    def build(*args: P.args, **kwargs: P.kwargs) -> Parent:
        return Parent(_FRAGMENT, {}, None, lambda children: render(children, *args, **kwargs))

    return build


# _FRAGMENT is the kind of a component's element.
_FRAGMENT = "fragment"


# AbilityBarHandler takes a click on the ability in slot, 0 to 3.
type AbilityBarHandler = Callable[[Player, int], object]


# ActionHandler takes one phase of a game action player used.
type ActionHandler = Callable[[Player, ActionPhase], object]


# OverlayHandler takes the stock overlay that now holds player's input.
type OverlayHandler = Callable[[Player, Overlay], object]


@dataclass(frozen=True, slots=True)
class Placement:
    """Placement is where a player's screen places the interface, in layout
    units from the screen's top left, where the screen is 1080 units tall:
    the screen's size, the HUD's frame, which is the middle 16:9 of a wider
    screen whose player keeps the HUD there, and the box of each element
    whose measure names it."""

    screen: Bounds
    hud: Bounds
    measured: Mapping[str, Bounds]


# PlacementHandler takes where player's screen places the interface.
type PlacementHandler = Callable[[Player, Placement], object]


class ShownAbility(TypedDict):
    """ShownAbility is the ability ability_display shows in one slot: name is
    its class name, whose window the game shows over it, image its picture, a
    path in the game's content as an image's src, and upgrades its bought
    tiers as Ability.upgrades, where bit 0 unlocks it."""

    name: str
    image: str
    upgrades: NotRequired[int]


class AbilityRow(TypedDict):
    """AbilityRow is the four abilities, in slot order, shown for one player;
    a None slot shows the game's own."""

    player: Player
    abilities: Sequence[ShownAbility | None]


def _js_text(value: str | float) -> str:
    """_js_text writes value as JavaScript's String does, so 3.0 reads 3."""
    if isinstance(value, float) and value.is_integer() and abs(value) < 1e21:
        return str(int(value))
    return str(value)


def _json(value: object) -> str | None:
    """_json encodes value as JSON.stringify does, or returns None for a value
    JSON cannot hold."""
    try:
        return json.dumps(value, separators=(",", ":"), ensure_ascii=False, allow_nan=False)
    except (TypeError, ValueError):
        return None


def _item_id(name: str) -> int:
    """_item_id names an item or ability the way the game does: the string
    token of its class name, MurmurHash2 of the name as written with the
    token seed 0x31415926."""
    # Seed the hash with the name's length.
    m = 0x5BD1E995
    data = name.encode()
    h = (0x31415926 ^ len(data)) & 0xFFFFFFFF
    i = 0

    # Mix in every whole four bytes.
    while len(data) - i >= 4:
        k = int.from_bytes(data[i : i + 4], "little")
        k = k * m & 0xFFFFFFFF
        k ^= k >> 24
        k = k * m & 0xFFFFFFFF
        h = h * m & 0xFFFFFFFF
        h ^= k
        i += 4

    # Mix in the last one to three bytes, then finish.
    rest = len(data) - i
    if rest >= 3:
        h ^= data[i + 2] << 16
    if rest >= 2:
        h ^= data[i + 1] << 8
    if rest >= 1:
        h ^= data[i]
        h = h * m & 0xFFFFFFFF
    h ^= h >> 13
    h = h * m & 0xFFFFFFFF
    return h ^ h >> 15


def _text(children: Child) -> str:
    """_text joins a label's text children."""
    if children is None or isinstance(children, (bool, Element)):
        return ""
    if isinstance(children, (str, int, float)):
        return _js_text(children)
    return "".join(_text(child) for child in children)


def _classes(names: str) -> list[str] | None:
    """_classes splits an element's class_ into its names, or None for
    none."""
    found = [name for name in names.split(" ") if name != ""]
    return found or None


def _entries(value: Mapping[str, str | float]) -> list[dict[str, str]]:
    """_entries encodes a map, such as a localized label's variables, as
    entries of text."""
    return [{"key": name, "value": _js_text(filled)} for name, filled in value.items()]


# _HEX matches a color's hex digits.
_HEX = re.compile(r"[0-9a-fA-F]{6}([0-9a-fA-F]{2})?")


def _color(value: str) -> int | None:
    """_color encodes "#rrggbb" or "#rrggbbaa" as 0xRRGGBBAA."""
    digits = value.removeprefix("#")
    if not _HEX.fullmatch(digits):
        return None
    return int(digits + "ff" if len(digits) == 6 else digits, 16)


def _length(value: Length) -> dict[str, Any]:
    """_length encodes a length as its case of the wire's Length."""
    if isinstance(value, (int, float)):
        return {"pixels": value}
    if value == "fit":
        return {"fit_children": True}
    if value == "fill":
        return {"fill": 1}
    return {"percent": float(value.rstrip("%"))}


def _edges(value: Edges) -> dict[str, float]:
    """_edges encodes edges."""
    if isinstance(value, (int, float)):
        return {"top": value, "right": value, "bottom": value, "left": value}
    if len(value) == 2:
        return {"top": value[0], "right": value[1], "bottom": value[0], "left": value[1]}
    return {"top": value[0], "right": value[1], "bottom": value[2], "left": value[3]}


def _gradient(value: Gradient) -> dict[str, Any]:
    """_gradient encodes a gradient, spacing colors without places evenly."""
    colors = value["colors"]
    at = value.get("at", ())
    last = max(1, len(colors) - 1)
    return {
        "shape": value.get("shape"),
        "stops": [
            {"at": at[index] if index < len(at) else index / last, "color": _color(each)}
            for index, each in enumerate(colors)
        ],
    }


def _transform(style: Style) -> dict[str, Any] | None:
    """_transform encodes a style's move, scale, turn and origin, or none."""
    translate = style.get("translate")
    scale = style.get("scale")
    rotate = style.get("rotate")
    origin = style.get("origin")
    if translate is None and scale is None and rotate is None and origin is None:
        return None
    translate_x, translate_y = translate or (None, None)
    scale_x, scale_y = (scale, scale) if isinstance(scale, (int, float)) else scale or (None, None)
    origin_x, origin_y = origin or (None, None)
    return {
        "translate_x": translate_x,
        "translate_y": translate_y,
        "scale_x": scale_x,
        "scale_y": scale_y,
        "rotate": rotate,
        "origin_x": origin_x,
        "origin_y": origin_y,
    }


def _token_of(name: str) -> int | None:
    """_token_of returns the game's id of an item or ability, or None for no
    name."""
    return _item_id(name) if name else None


def _motion(value: float | Transition) -> Transition:
    """_motion returns a transition, which a number gives as its seconds
    alone."""
    return {"seconds": value} if isinstance(value, (int, float)) else value


def _hold(props: Mapping[str, Any]) -> Callable[[Player, RangeEvent], object] | None:
    """_hold returns the handler of the holds on a range, or None when the mod
    follows none. A move's values go to on_move, each other phase to on_hold,
    and a release's values to on_change too."""
    on_change, on_hold, on_move = props.get("on_change"), props.get("on_hold"), props.get("on_move")
    if on_change is None and on_hold is None and on_move is None:
        return None

    def held(player: Player, event: RangeEvent) -> None:
        if event.phase is None:
            return
        if event.phase == "moved":
            if on_move is not None:
                on_move(player, list(event.values))
            return
        if on_hold is not None:
            on_hold(player, event.handle, event.phase)
        if on_change is not None and event.phase == "released":
            on_change(player, list(event.values))

    return held
