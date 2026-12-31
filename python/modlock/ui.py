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
on_change runs with every value as the player lets go of a handle, and its
on_hold with each grab, release and cancellation by the handle's name, and its on_move with
every value while the player drags, at most ten times a second. The value the mod draws
is the truth; the player's edit shows until the mod's next value for that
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

import re
from collections.abc import Callable, Sequence
from typing import Concatenate, Unpack

from . import (
    ActionPhase,
    Connection,
    GameAction,
    Overlay,
    Player,
    PlayerReturnedEvent,
    RangeEvent,
    UiPlacementEvent,
    UiWindowEvent,
    Wheel,
    _serve_ui,  # pyright: ignore[reportPrivateUsage]
    _UiHandlers,  # pyright: ignore[reportPrivateUsage]
    _watch_players,  # pyright: ignore[reportPrivateUsage]
    on_player_return,
    read_field,
)
from ._interface import screen as _screen
from ._interface import view as _view
from ._interface import wire as _wire
from ._interface.element import FRAGMENT as _FRAGMENT
from ._interface.element import Child, Element, Parent
from ._interface.element import freeze as _freeze
from ._interface.rows import MAX_WINDOW as _MAX_WINDOW
# A name imported as itself is not used here: it is for mods.
from ._interface.rows import ListRow as ListRow
from ._interface.rows import Rows as Rows
from ._interface.types import (
    AbilityBarHandler,
    AbilityRow,
    AbilityTip as AbilityTip,
    ActionHandler,
    AvatarProps,
    Binding as Binding,
    ButtonProps,
    Cycle as Cycle,
    DropdownProps,
    Edges as Edges,
    ElementProps,
    EntryProps,
    Gradient as Gradient,
    HeroLook as HeroLook,
    HeroProps,
    HudPart,
    ImageProps,
    InputProps as InputProps,
    ItemDisplayOverride as ItemDisplayOverride,
    LabelProps,
    LayoutProps,
    Length as Length,
    ListProps,
    MinimapBounds as MinimapBounds,
    MinimapMarker as MinimapMarker,
    Overflow as Overflow,
    OverlayHandler,
    Percent as Percent,
    Placement,
    PlacementHandler,
    RangeHandle as RangeHandle,
    RangeProps,
    Scaling as Scaling,
    Shadow as Shadow,
    ShownAbility as ShownAbility,
    SliderProps,
    Style as Style,
    TimelineStep,
    ToggleProps,
    TopBarBadge as TopBarBadge,
    TopBarRow as TopBarRow,
    Transition as Transition,
    pct as pct,
)

# _generations holds each occupied slot's connection generation from the last
# player list, to tell a new player in a slot from the one before.
_generations: dict[int, int] = {}

# _now is the game clock at the last frame, in seconds.
_now = 0.0

# _next_notice numbers the next notice, which keys it in the stack.
_next_notice = 0

# _next_cue numbers the next sound, so the renderer plays each once.
_next_cue = 1

# _next_run numbers the next timeline run, so each play is a new run.
_next_run = 1

# _MAX_CUES is how many sounds the root keeps, so a player whose screens come
# slower than the mod plays sounds misses none of the last few.
_MAX_CUES = 8

# _MAX_NOTICES bounds the stack; a newer notice pushes out the oldest.
_MAX_NOTICES = 4


def panel(**props: Unpack[ElementProps]) -> Parent:
    """panel groups its children."""
    return Parent("panel", props)


def label(**props: Unpack[LabelProps]) -> Parent:
    """label shows its text children, joined, or the game's text for its
    token."""
    return Parent("label", props)


def image(**props: Unpack[ImageProps]) -> Element:
    """image shows a picture from the game's content."""
    return Element("image", props)


def hero(**props: Unpack[HeroProps]) -> Element:
    """hero shows one of the game's pictures of a hero."""
    return Element("hero", props)


def avatar(**props: Unpack[AvatarProps]) -> Element:
    """avatar shows a player's Steam picture."""
    return Element("avatar", props)


def button(**props: Unpack[ButtonProps]) -> Parent:
    """button holds its children and calls on_press when pressed."""
    return Parent("button", props)


def entry(**props: Unpack[EntryProps]) -> Element:
    """entry is a box the player types a line into."""
    return Element("entry", props)


def slider(**props: Unpack[SliderProps]) -> Element:
    """slider is a bar the player drags to a number."""
    return Element("slider", props)


def range_(**props: Unpack[RangeProps]) -> Element:
    """range_ is a track with several handles the player drags."""
    return Element("range", props)


def list_(**props: Unpack[ListProps]) -> Element:
    """list_ scrolls rows far more numerous than an interface's nodes may be,
    such as a leaderboard of every player; the player's game builds panels
    only for the rows in view."""
    return Element("list", props)


def toggle(**props: Unpack[ToggleProps]) -> Parent:
    """toggle is a box the player checks, labeled by its text children."""
    return Parent("toggle", props)


def dropdown(**props: Unpack[DropdownProps]) -> Element:
    """dropdown lets the player pick one of its options."""
    return Element("dropdown", props)


def layout(**props: Unpack[LayoutProps]) -> Element:
    """layout loads a layout from the mod's content addon."""
    return Element("layout", props)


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


def show(player: Player, root: Child) -> bool:
    """show replaces the interface the mod shows player with root. A player
    who left and a mod that restarted show nothing until the next call."""
    _view.of(player).root = _freeze(root)
    return _screen.draw(player)


def hide_hud(player: Player, parts: Sequence[HudPart]) -> bool:
    """hide_hud hides parts of the game's own HUD from player until the next
    call; an empty list shows them all again."""
    _view.of(player).hud = list(parts)
    return _screen.draw(player)


def free_cursor(player: Player, free: bool) -> bool:
    """free_cursor shows player's mouse cursor while free is True, so they can
    click the mod's panels, such as a pick screen, without holding Tab. Passing
    False puts the cursor away and gives the mouse back to aiming. While the
    cursor is up, a click on one of the mod's panels goes to that panel, and the
    hero does not shoot. A click anywhere else fires the weapon, and the camera
    and movement keep working. If the player should not shoot while the screen
    is up, block the fire buttons with player.block_input, and release them when
    the screen hides. Blocking cannot stop the camera turning or the hero
    walking, because the game reads those from the mouse and movement axes, not
    from the buttons. The player can also put the cursor away with the game's
    own keys. It then stays away when the mod draws a new screen, until the next
    call with True shows it again."""
    view = _view.of(player)
    view.cursor = free
    if free:
        view.asks += 1
    return _screen.draw(player)


def ability_bar_presses(player: Player, on_press: AbilityBarHandler | None = None) -> bool:
    """ability_bar_presses calls on_press with the slot, 0 to 3, each time
    player clicks the icon or upgrade pips of an ability on the game's own
    ability bar, as the game does when it trains one with Tab held; without
    on_press the clicks stop reaching the mod. The game answers a click from
    the hero's own abilities, and sends nothing for an ability replace_ability
    gave, so a mod that replaces abilities answers here, with train_ability. A
    click the game answers itself, with upgrade_ability, reaches the mod both
    ways. Clicks reach the mod only while its screen holds the player's HUD: a
    player who left, or whose session ended, sends none."""
    _view.of(player).bar = on_press
    return _screen.draw(player)


def follow_action(
    player: Player, action: GameAction, on_phase: ActionHandler | None = None
) -> bool:
    """follow_action calls on_phase with each phase of action, a game action
    such as "scoreboard", each time player uses it, on whichever key they
    bound it to: "pressed" once, then "released" or "cancelled" once. The
    game still does what the action does. A press made while a stock overlay,
    such as chat, the shop or the escape menu, has the player's input reports
    nothing, and one held as such an overlay opens is cancelled. Without
    on_phase the mod stops following. Actions reach the mod only while its
    screen holds the player's HUD."""
    actions = _view.of(player).actions
    if on_phase is None:
        actions.pop(action, None)
    else:
        actions[action] = on_phase
    return _screen.draw(player)


def follow_overlay(player: Player, on_change: OverlayHandler | None = None) -> bool:
    """follow_overlay calls on_change with the stock overlay, such as "chat",
    "shop" or "escape_menu", that holds player's input: first the current
    one, then each time a different one takes it, or "none" as the game gets
    it back. When several are open it names the first of chat, the shop, the
    build editor, the item draft, a popup and the escape menu. Without
    on_change the mod stops following."""
    _view.of(player).overlay = on_change
    return _screen.draw(player)


def follow_placement(player: Player, on_place: PlacementHandler | None = None) -> bool:
    """follow_placement calls on_place with where player's screen places the
    interface: the whole placement first, then again each time any part of
    it moves, such as when the player changes resolution or an element's
    layout settles. Elements that share a measure report one box. Without
    on_place the mod stops following."""
    _view.of(player).placement = on_place
    return _screen.draw(player)


def in_hud_frame(player: Player, on: bool) -> bool:
    """in_hud_frame draws player's interface inside the HUD's frame instead
    of the whole screen. The frame is the screen itself, except on a screen
    wider than 16:9 where the player keeps the HUD in its middle 16:9, so an
    interface aligned to the frame's edges lines up with the game's HUD."""
    _view.of(player).hud_frame = on
    return _screen.draw(player)


def over_shop(player: Player, on: bool) -> bool:
    """over_shop keeps player's interface visible and clickable while the
    player has the stock shop open, in a client that otherwise hides
    interfaces under it. It covers the whole interface, so show only what
    belongs beside the shop while follow_overlay reports "shop". The escape
    menu and popups still hide it."""
    _view.of(player).over_shop = on
    return _screen.draw(player)


def ability_display(viewer: Player, rows: Sequence[AbilityRow] = ()) -> bool:
    """ability_display shows viewer each row's abilities in place of the ones
    the game shows for that player's hero: on the player's row of the game's
    Tab screen, and for viewer's own row on viewer's ability bar too, in the
    game's frame, ring and pips, with the game's ability window over each. The
    game draws these from the hero's standard abilities, so one
    replace_ability gave shows as the ability it replaced. Without rows the
    game's own come back, as they do when viewer leaves or the session ends.
    Rows match the Tab screen's by the player's name and else by the hero's,
    which a bot's row shows, so each row's player should have a hero."""
    _view.of(viewer).display = list(rows[:64])
    return _screen.draw(viewer)


def minimap_markers(
    viewer: Player,
    markers: Sequence[MinimapMarker] = (),
    bounds: MinimapBounds | None = None,
) -> bool:
    """minimap_markers places custom icons or colored dots at world positions
    on viewer's minimap, keeping each marker by id across updates. Without
    markers they are removed; without bounds the host fills the active map's
    minimap bounds."""
    view = _view.of(viewer)
    view.minimap_markers = list(markers[:64])
    view.minimap_bounds = bounds
    return _screen.draw(viewer)


def top_bar_display(viewer: Player, rows: Sequence[TopBarRow] = ()) -> bool:
    """top_bar_display replaces chosen players' portraits or adds corner badges
    to their portraits on viewer's top bar. Without rows the game's own top bar
    comes back."""
    _view.of(viewer).top_bar_display = list(rows[:64])
    return _screen.draw(viewer)


def unsecured_souls(viewer: Player, amount: int | None = None) -> bool:
    """unsecured_souls replaces the unsecured-souls number shown under viewer's
    souls; pass None to restore the game's own count."""
    _view.of(viewer).unsecured_souls = None if amount is None else max(0, int(amount))
    return _screen.draw(viewer)


def item_display(viewer: Player, overrides: Sequence[ItemDisplayOverride] = ()) -> bool:
    """item_display replaces base game items' icons, names and descriptions in
    viewer's HUD slots, Tab scoreboard and item tooltips. Without overrides the
    game's own item display comes back."""
    _view.of(viewer).item_display = list(overrides[:32])
    return _screen.draw(viewer)


# _ABILITY_BAR_NODE matches the node of a click on the game's ability bar.
_ABILITY_BAR_NODE = re.compile(r"ability:([0-3])")


def cursor_free(player: Player) -> bool | None:
    """cursor_free reports whether player's mouse cursor is up now, whether the
    mod freed it with free_cursor or the player freed it with the game's own
    keys. It is None while the player does not have a hero, because the game
    keeps the cursor's state on the hero."""
    pawn = player.pawn()
    if pawn is None:
        return None
    value = read_field(pawn.entity, "CCitadelPlayer_MovementServices", "m_bHasFreeCursor", "bool")
    return value if isinstance(value, bool) else None


def sheet(path: str) -> bool:
    """sheet adds the style sheet at path in the mod's content styles
    directory, such as "hud.css", to every interface the mod shows, after the
    sheets added before it. Adding a sheet again changes nothing. A path is
    letters, digits, "_", "-" and "." in segments separated by "/", ending in
    ".css"; another adds nothing and returns False."""
    # Refuse a path the renderer cannot load.
    if not path.endswith(".css") or not all(
        _NAME.fullmatch(part) and part != ".." for part in path.split("/")
    ):
        return False

    # Draw every interface with it.
    _screen.add_sheet(path)
    return True


# _NAME matches one segment of a sheet's path, and a route's name.
_NAME = re.compile(r"[\w.-]+", re.ASCII)


def route(player: Player, name: str, value: object) -> bool:
    """route sends player value under name, for every layout of the mod to
    read with Modlock.route, until the next call; None removes it. A name is
    letters, digits, "_", "-" and ".", and the value is anything json.dumps
    takes. A route with another name, or a value JSON cannot hold, sends
    nothing and returns False."""
    # Refuse a name no attribute can carry and a value JSON cannot hold.
    encoded = None if value is None else _wire.to_json(value)
    if not _NAME.fullmatch(name) or (value is not None and encoded is None):
        return False

    # Store the value, or forget the route, and redraw.
    routes = _view.of(player).routes
    if encoded is None:
        routes.pop(name, None)
    else:
        routes[name] = encoded
    return _screen.draw(player)


def hide(player: Player) -> bool:
    """hide removes the interface, the routes and the notices the mod shows
    player."""
    return _screen.clear(player)


def toast(player: Player, text: str, seconds: float = 4) -> bool:
    """toast shows player text in a notice at the lower left for seconds.
    Notices stack, newest last, slide in, and fade as they expire."""
    global _next_notice
    view = _view.of(player)
    view.notices = [*view.notices, _view.Notice(_next_notice, text, _now + seconds)][-_MAX_NOTICES:]
    _next_notice += 1
    return _screen.draw(player)


def ui_sound(player: Player, sound: str, seconds: float = 0) -> bool:
    """ui_sound plays the game's sound event sound, such as
    "UI.ItemDraft.Start", in player's game alone, once; seconds cuts it after
    that long, keeping only its start. It plays with the next screen the
    player reads, and not at all if the player reads it only after the mod's
    next few sounds."""
    global _next_cue
    view = _view.of(player)
    view.cues = [*view.cues, {"number": _next_cue, "sound": sound, "seconds": seconds}][-_MAX_CUES:]
    _next_cue += 1
    return _screen.draw(player)


def play_timeline(
    player: Player, id: str, steps: Sequence[TimelineStep], game_clock: bool = False
) -> bool:
    """play_timeline starts timeline id in player's interface, or starts it
    again from its start, taking back the looks its last run gave. Its steps
    run on the player's own time, or, with game_clock, hold while the game is
    paused. A finished timeline keeps its last looks until it is played again
    or cancelled. A renderer that reloads mid-run shows the run's last looks
    and plays none of its sounds."""
    global _next_run
    view = _view.of(player)
    view.timelines = {
        **view.timelines,
        id: {
            "id": id,
            "run": _next_run,
            "clock": "game" if game_clock else "wall",
            "steps": [
                {
                    "at": step["at"],
                    "measure": step.get("measure", ""),
                    "classes": _wire.classes(step.get("class_")),
                    "style": _wire.style(step.get("style")),
                    "sound": step.get("sound", ""),
                    "seconds": step.get("seconds", 0),
                }
                for step in steps
            ],
        },
    }
    _next_run += 1
    return _screen.draw(player)


def cancel_timeline(player: Player, id: str) -> bool:
    """cancel_timeline stops timeline id in player's interface, taking back
    its looks and playing none of its sounds still to come."""
    view = _view.of(player)
    if id not in view.timelines:
        return True
    view.timelines = {key: value for key, value in view.timelines.items() if key != id}
    return _screen.draw(player)


def _act(player: Player, action: GameAction, phase: ActionPhase) -> None:
    """_act runs the handler of the game action the player used."""
    view = _view.views.get(player.slot)
    handler = None if view is None else view.actions.get(action)
    if handler is not None:
        handler(player, phase)


def _placed(event: UiPlacementEvent) -> None:
    """_placed runs the handler of the mod that follows the player's placement."""
    view = _view.views.get(event.player.slot)
    if view is not None and view.placement is not None:
        measured = {each.name: each.bounds for each in event.measured}
        view.placement(event.player, Placement(event.screen, event.hud, measured))


def _overlaid(player: Player, overlay: Overlay) -> None:
    """_overlaid runs the handler of the mod that follows the player's overlays."""
    view = _view.views.get(player.slot)
    if view is not None and view.overlay is not None:
        view.overlay(player, overlay)


def _press(player: Player, node: str, action: str = "") -> None:
    """_press runs the handler of the button the player pressed, or of the
    layout binding whose panel the action names."""
    # A click on the game's ability bar names its slot, which no button's id
    # does.
    bar = _ABILITY_BAR_NODE.fullmatch(node)
    if bar:
        view = _view.views.get(player.slot)
        if view is not None and view.bar is not None:
            view.bar(player, int(bar[1]))
        return
    screen = _screen.screens.get(player.slot)
    key = f"{node} {action}" if action else node
    pressed = None if screen is None else screen.presses.get(key)
    if pressed is not None:
        pressed(player)


def _change(player: Player, node: str, value: str | float | bool | int | Wheel | RangeEvent | None) -> None:
    """_change runs the handler of the input the player changed, with its
    value as the host checked it."""
    screen = _screen.screens.get(player.slot)
    if screen is None:
        return
    if isinstance(value, RangeEvent):
        held = screen.holds.get(node)
        if held is not None:
            held(player, value)
        return
    if isinstance(value, Wheel):
        wheeled = screen.wheels.get(node)
        if wheeled is not None:
            wheeled(player, value)
        return
    changed = screen.changes.get(node)
    if changed is not None:
        changed(player, value)


def _tick(seconds: float) -> None:
    """_tick advances the clock to the frame at seconds and fades expiring
    notices."""
    global _now
    _now = seconds
    for view in list(_view.views.values()):
        if not view.notices:
            continue
        view.notices = [notice for notice in view.notices if notice.until > _now]
        _screen.draw(view.player)


def _windowed(event: UiWindowEvent) -> None:
    """_windowed draws the window of a list a player's screen asks for."""
    slot = event.player.slot
    view, screen = _view.views.get(slot), _screen.screens.get(slot)
    if view is None or screen is None or event.node not in screen.lists:
        return
    view.windows[event.node] = (event.first, min(event.count, _MAX_WINDOW), event.focus)
    _screen.draw(view.player)


def _forget(players: list[Connection]) -> None:
    """_forget drops the view and screen of each slot whose player left, or
    whose connection a new player took, so a new player starts from nothing."""
    global _generations
    present = {connection.player.slot: connection.generation for connection in players}
    for slot, generation in _generations.items():
        if present.get(slot) != generation:
            _view.views.pop(slot, None)
            _screen.screens.pop(slot, None)
    _generations = present


_watch_players(_forget)

_serve_ui(
    _UiHandlers(
        press=_press,
        change=_change,
        act=_act,
        overlay=_overlaid,
        placement=_placed,
        window=_windowed,
        tick=_tick,
    )
)


@on_player_return
def _returned(returned: PlayerReturnedEvent) -> None:
    """_returned sends a returning player their whole interface, which their
    client lost while they were away."""
    slot = returned.connection.player.slot
    if slot in _view.views:
        _screen.screens.pop(slot, None)
        _view.views[slot].windows.clear()
        _screen.draw(_view.views[slot].player)
