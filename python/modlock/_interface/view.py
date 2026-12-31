"""view holds what the mod shows each player: the interface it drew, and what
else it asked of their screen."""

from dataclasses import dataclass, field
from typing import Any

from .. import GameAction, Player
from .element import Child
from .types import (
    AbilityBarHandler,
    AbilityRow,
    ActionHandler,
    HudPart,
    ItemDisplayOverride,
    MinimapBounds,
    MinimapMarker,
    OverlayHandler,
    PlacementHandler,
    TopBarRow,
)


@dataclass(frozen=True, slots=True)
class Notice:
    """Notice is one toast, shown until the game clock passes until."""

    id: int
    text: str
    until: float


@dataclass(slots=True)
class View:
    """View is what the mod shows one player: its interface and its
    notices."""

    player: Player
    root: Child = None
    hud: list[HudPart] = field(default_factory=lambda: list[HudPart]())
    # cursor is true while the mod frees the player's mouse cursor.
    cursor: bool = False
    # asks counts the mod's calls that freed the cursor.
    asks: int = 0
    # routes maps each route's name to its value as JSON.
    routes: dict[str, str] = field(default_factory=lambda: dict[str, str]())
    # cues are the last sounds played, which the renderer plays once each.
    cues: list[dict[str, Any]] = field(default_factory=lambda: list[dict[str, Any]]())
    # timelines are the timelines the mod plays, by id.
    timelines: dict[str, dict[str, Any]] = field(default_factory=lambda: dict[str, dict[str, Any]]())
    # bar takes clicks on the game's ability bar, while the mod asks for them.
    bar: AbilityBarHandler | None = None
    # actions takes each phase of the game actions the mod follows.
    actions: dict[GameAction, ActionHandler] = field(
        default_factory=lambda: dict[GameAction, ActionHandler]()
    )
    # overlay takes each stock overlay change, while the mod follows them.
    overlay: OverlayHandler | None = None
    # placement takes each placement report, while the mod follows placement.
    placement: PlacementHandler | None = None
    # hud_frame is true while the interface is drawn in the HUD's frame.
    hud_frame: bool = False
    # over_shop is true while the interface stays up over the stock shop.
    over_shop: bool = False
    # display is the abilities shown on Tab's rows and the ability bar.
    display: list[AbilityRow] = field(default_factory=lambda: list[AbilityRow]())
    # minimap_markers are the custom markers drawn on the game's minimap.
    minimap_markers: list[MinimapMarker] = field(default_factory=lambda: list[MinimapMarker]())
    # minimap_bounds overrides the map bounds when the mod supplies them.
    minimap_bounds: MinimapBounds | None = None
    # top_bar_display overrides player portraits and badges on the game's top bar.
    top_bar_display: list[TopBarRow] = field(default_factory=lambda: list[TopBarRow]())
    # unsecured_souls overrides the game's unsecured-souls readout when set.
    unsecured_souls: int | None = None
    # item_display overrides base items' icons, names and descriptions.
    item_display: list[ItemDisplayOverride] = field(default_factory=lambda: list[ItemDisplayOverride]())
    notices: list[Notice] = field(default_factory=lambda: list[Notice]())
    # windows holds the window the player's screen shows of each list, by
    # the list's node id: the place of the first row, how many, and the key
    # of the row with the focus.
    windows: dict[str, tuple[int, int, str]] = field(default_factory=lambda: dict[str, tuple[int, int, str]]())


# views holds what the mod shows each player, by slot.
views: dict[int, View] = {}


def of(player: Player) -> View:
    """of returns what the mod shows player, made empty the first time."""
    view = views.get(player.slot)
    if view is None:
        view = views[player.slot] = View(player)
    return view
