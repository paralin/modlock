"""screen holds the screen each player has, and the one way it changes: draw
lays out the player's view, sends the host what differs and keeps what the host
accepted."""

from collections.abc import Sequence
from typing import Any

from .. import (
    HEROES,
    Player,
    _call,  # pyright: ignore[reportPrivateUsage]
    players,
)
from .element import Child, Element, Parent
from .place import Layout, Screen, place
from .types import (
    AbilityRow,
    ItemDisplayOverride,
    MinimapMarker,
    Style,
    TopBarRow,
    Transition,
)
from .view import Notice, View, of, views
from .wire import color, item_id

# screens holds each player's interface by slot.
screens: dict[int, Screen] = {}

# _sheets lists the mod's style sheets, in the order the mod added them.
_sheets: list[str] = []

# _NOTICE_TRANSITION, _NOTICE_ENTER and _NOTICE_EXIT slide a notice in from
# the left and fade it out when it expires.
_NOTICE_TRANSITION: Transition = {"seconds": 0.25, "easing": "out"}

_NOTICE_ENTER: Style = {"opacity": 0, "translate": (-16, 0)}

_NOTICE_EXIT: Style = {"opacity": 0}

# _NOTICE is how one notice looks.
_NOTICE: Style = {
    "horizontal_align": "left",
    "margin": (4, 0, 0, 0),
    "padding": (5, 10),
    "background": "#101418d8",
    "color": "#f2f2f2",
    "font_size": 16,
    "border_radius": 4,
    "transition": _NOTICE_TRANSITION,
}

# _NOTICES places the stack of them.
_NOTICES: Style = {
    "width": "fit",
    "height": "fit",
    "flow": "down",
    "horizontal_align": "left",
    "vertical_align": "bottom",
    "margin": (0, 0, 340, 24),
    "transition": _NOTICE_TRANSITION,
}

# _HERO_NAMES maps each hero's id to its game name.
_HERO_NAMES = {each.id: each.name for each in HEROES}


def draw(player: Player) -> bool:
    """draw sends what changed in player's interface and notices."""
    # Render the player's view and any notices against the last screen sent.
    view = of(player)
    root = (view.root, bool(view.notices) and _notices(view.notices))
    previous = screens.get(player.slot)
    display = _display_rows(player, view.display)
    top_bar = _top_bar_rows(view.top_bar_display)

    def render(previous: Screen | None) -> Screen:
        return _render(previous, root, view, display, top_bar)

    following = render(previous)
    change = _diff(previous, following)

    # Send the change; a failed send means the player may have left, so send
    # the screen whole.
    if change is not None and not _send(player, change):
        whole = render(None)
        if not _send(player, _diff(None, whole) or {}):
            screens.pop(player.slot, None)
            return False
        screens[player.slot] = whole
        _forget_windows(view, whole)
        return True

    # Keep the screen the player now holds.
    screens[player.slot] = following
    _forget_windows(view, following)
    return True


def _forget_windows(view: View, screen: Screen) -> None:
    """_forget_windows drops view's windows of lists screen does not hold."""
    for id in [id for id in view.windows if id not in screen.lists]:
        del view.windows[id]


def _send(player: Player, change: dict[str, Any]) -> bool:
    """_send asks the host to apply change to player's interface."""
    return _call("Ui", "UiRequest", {"player": player, "change": change}) is not None


def _display_rows(viewer: Player, rows: Sequence[AbilityRow]) -> list[dict[str, Any]]:
    """_display_rows puts rows on the wire for viewer, with each player's name
    and hero as the Tab screen shows them now."""
    # Read the names once, and each hero's class from its id.
    if not rows:
        return []
    names = {connection.player.slot: connection.name for connection in players()}
    encoded: list[dict[str, Any]] = []
    for row in rows:
        pawn = row["player"].pawn()
        hero = None if pawn is None else _HERO_NAMES.get(pawn.hero)
        abilities: list[dict[str, Any]] = []
        for shown in row["abilities"][:4]:
            abilities.append(
                {
                    "ability": item_id(shown["name"]) if shown and shown["name"] else 0,
                    "image": shown["image"] if shown else "",
                    "upgrades": shown.get("upgrades", 0) if shown else 0,
                }
            )
        encoded.append(
            {
                "player": row["player"],
                # A Steam name is at most 32 characters, within the host's 128
                # bytes.
                "name": names.get(row["player"].slot, "")[:32],
                "hero": hero or "",
                "own": row["player"].slot == viewer.slot,
                "abilities": abilities,
            }
        )
    return encoded


def _top_bar_rows(rows: Sequence[TopBarRow]) -> list[dict[str, Any]]:
    """_top_bar_rows puts top-bar portrait and badge overrides on the wire with
    each player's current name and hero."""
    if not rows:
        return []
    names = {connection.player.slot: connection.name for connection in players()}
    encoded: list[dict[str, Any]] = []
    for row in rows:
        pawn = row["player"].pawn()
        hero = None if pawn is None else _HERO_NAMES.get(pawn.hero)
        badge = row.get("badge")
        badges = row.get("badges")
        encoded.append(
            {
                "player": row["player"],
                "name": names.get(row["player"].slot, "")[:32],
                "hero": hero or "",
                "portrait": row.get("portrait", ""),
                "badge": None
                if badge is None
                else {
                    "image": badge.get("image", ""),
                    "color": color(badge.get("color")) or 0,
                    "text": badge.get("text", ""),
                    "size": badge.get("size", 0),
                },
                "badges": [
                    {
                        "image": item_badge.get("image", ""),
                        "color": color(item_badge.get("color")) or 0,
                        "text": item_badge.get("text", ""),
                        "size": item_badge.get("size", 0),
                    }
                    for item_badge in badges
                ]
                if badges
                else [],
            }
        )
    return encoded


def _minimap_markers(markers: Sequence[MinimapMarker]) -> list[dict[str, Any]]:
    """_minimap_markers encodes custom minimap markers for the root node."""
    return [
        {
            "id": marker["id"],
            "x": marker["x"],
            "y": marker["y"],
            "image": marker.get("image", ""),
            "color": color(marker.get("color")) or 0,
            "size": marker.get("size", 0),
            "z_index": marker.get("z_index", 0),
        }
        for marker in markers
    ]


def _item_overrides(overrides: Sequence[ItemDisplayOverride]) -> list[dict[str, Any]]:
    """_item_overrides encodes base item HUD overrides for the root node."""
    return [
        {
            "item": override["item"],
            "css_class": override.get("css_class", ""),
            "image": override.get("image", ""),
            "name": override.get("name", ""),
            "description": override.get("description", ""),
            "hide_tier": bool(override.get("hide_tier", False)),
            "hide_price": bool(override.get("hide_price", False)),
        }
        for override in overrides
    ]


def _notices(stack: list[Notice]) -> Element:
    """_notices stacks the notices at the lower left, newest at the bottom,
    clear of the game's health, weapon and spirit stats and the status icons
    above them."""
    labels = [
        Parent("label", {"key": notice.id, "style": _NOTICE, "enter": _NOTICE_ENTER, "exit": _NOTICE_EXIT})[notice.text]
        for notice in stack
    ]
    # The stack fades with its last notice.
    return Parent("panel", {"style": _NOTICES, "exit": _NOTICE_EXIT})[labels]


def _render(
    previous: Screen | None,
    root: Child,
    view: View,
    display: list[dict[str, Any]],
    top_bar: list[dict[str, Any]],
) -> Screen:
    """_render lays root out as nodes, keeping the ids of elements that stayed
    in place, beside a node for each route."""
    # The root is the full-screen panel the elements hang from, and it lists
    # the parts of the game's HUD to hide, whether the cursor is free, the
    # mod's sheets and its last sounds.
    layout = Layout(previous, view.windows)
    layout.add(
        {
            "id": "",
            "kind": "panel",
            "children": place(layout, root, "/"),
            "hide_hud": list(view.hud),
            "free_cursor": view.cursor,
            "free_cursor_asks": view.asks,
            "sheets": list(_sheets),
            "cues": list(view.cues),
            "timelines": list(view.timelines.values()),
            "ability_bar_presses": view.bar is not None,
            "game_actions": sorted(view.actions),
            "follows_overlay": view.overlay is not None,
            "follows_placement": view.placement is not None,
            "frame": "hud" if view.hud_frame else "screen",
            "over_shop": view.over_shop,
            "ability_display": display,
            "minimap_markers": _minimap_markers(view.minimap_markers),
            "minimap_bounds": None if view.minimap_bounds is None else dict(view.minimap_bounds),
            "top_bar_display": top_bar,
            "unsecured_souls": view.unsecured_souls,
            "item_display": _item_overrides(view.item_display),
        }
    )

    # A route's id holds a colon, which no element's id does.
    for name, data in view.routes.items():
        layout.add({"id": f"route:{name}", "kind": "route", "route": name, "data": data})
    return layout.screen


def _diff(previous: Screen | None, following: Screen) -> dict[str, Any] | None:
    """_diff returns the change from previous to following, or None when
    nothing changed."""
    before = {} if previous is None else previous.nodes
    changed = [node for id, (node, encoded) in following.nodes.items() if id not in before or before[id][1] != encoded]
    removed = [id for id in before if id not in following.nodes]
    if previous is not None and not changed and not removed:
        return None
    return {"reset": previous is None, "set": changed, "removed": removed}


def draw_all() -> None:
    """draw_all draws every player's interface again."""
    for view in list(views.values()):
        draw(view.player)


def add_sheet(path: str) -> None:
    """add_sheet adds the style sheet at path to every interface after those
    there are, unless it is among them."""
    if path not in _sheets:
        _sheets.append(path)
        draw_all()


def clear(player: Player) -> bool:
    """clear removes everything the mod shows player."""
    views.pop(player.slot, None)
    screens.pop(player.slot, None)
    return _send(player, {"reset": True})
