def show(player: Player, root: Child) -> bool:
    """show replaces the interface the mod shows player with root. A player
    who left and a mod that restarted show nothing until the next call."""
    _view(player).root = _freeze(root)
    return _draw(player)


def hide_hud(player: Player, parts: Sequence[HudPart]) -> bool:
    """hide_hud hides parts of the game's own HUD from player until the next
    call; an empty list shows them all again."""
    _view(player).hud = list(parts)
    return _draw(player)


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
    view = _view(player)
    view.cursor = free
    if free:
        view.asks += 1
    return _draw(player)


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
    _view(player).bar = on_press
    return _draw(player)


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
    actions = _view(player).actions
    if on_phase is None:
        actions.pop(action, None)
    else:
        actions[action] = on_phase
    return _draw(player)


def follow_overlay(player: Player, on_change: OverlayHandler | None = None) -> bool:
    """follow_overlay calls on_change with the stock overlay, such as "chat",
    "shop" or "escape_menu", that holds player's input: first the current
    one, then each time a different one takes it, or "none" as the game gets
    it back. When several are open it names the first of chat, the shop, the
    build editor, the item draft, a popup and the escape menu. Without
    on_change the mod stops following."""
    _view(player).overlay = on_change
    return _draw(player)


def follow_placement(player: Player, on_place: PlacementHandler | None = None) -> bool:
    """follow_placement calls on_place with where player's screen places the
    interface: the whole placement first, then again each time any part of
    it moves, such as when the player changes resolution or an element's
    layout settles. Elements that share a measure report one box. Without
    on_place the mod stops following."""
    _view(player).placement = on_place
    return _draw(player)


def in_hud_frame(player: Player, on: bool) -> bool:
    """in_hud_frame draws player's interface inside the HUD's frame instead
    of the whole screen. The frame is the screen itself, except on a screen
    wider than 16:9 where the player keeps the HUD in its middle 16:9, so an
    interface aligned to the frame's edges lines up with the game's HUD."""
    _view(player).hud_frame = on
    return _draw(player)


def over_shop(player: Player, on: bool) -> bool:
    """over_shop keeps player's interface visible and clickable while the
    player has the stock shop open, in a client that otherwise hides
    interfaces under it. It covers the whole interface, so show only what
    belongs beside the shop while follow_overlay reports "shop". The escape
    menu and popups still hide it."""
    _view(player).over_shop = on
    return _draw(player)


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
    _view(viewer).display = list(rows[:64])
    return _draw(viewer)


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
                    "ability": _item_id(shown["name"]) if shown and shown["name"] else 0,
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


# _HERO_NAMES maps each hero's id to its game name.
_HERO_NAMES = {each.id: each.name for each in HEROES}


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
    # Refuse a path the renderer cannot load, and keep a sheet added before.
    if not is_sheet_path(path):
        return False
    if path in _sheets:
        return True

    # Redraw every interface with the new sheet.
    _sheets.append(path)
    for view in list(_views.values()):
        _draw(view.player)
    return True


# _sheets lists the mod's style sheets, in the order the mod added them.
_sheets: list[str] = []


def route(player: Player, name: str, value: object) -> bool:
    """route sends player value under name, for every layout of the mod to
    read with Modlock.route, until the next call; None removes it. A name is
    letters, digits, "_", "-" and ".", and the value is anything json.dumps
    takes. A route with another name, or a value JSON cannot hold, sends
    nothing and returns False."""
    # Refuse a name no attribute can carry and a value JSON cannot hold.
    encoded = None if value is None else _json(value)
    if not is_route_name(name) or (value is not None and encoded is None):
        return False

    # Store the value, or forget the route, and redraw.
    routes = _view(player).routes
    if encoded is None:
        routes.pop(name, None)
    else:
        routes[name] = encoded
    return _draw(player)


def hide(player: Player) -> bool:
    """hide removes the interface, the routes and the notices the mod shows
    player."""
    _views.pop(player.slot, None)
    _screens.pop(player.slot, None)
    return _send(player, {"reset": True})


def toast(player: Player, text: str, seconds: float = 4) -> bool:
    """toast shows player text in a notice at the lower left for seconds.
    Notices stack, newest last, slide in, and fade as they expire."""
    global _next_notice
    view = _view(player)
    view.notices = [*view.notices, _Notice(_next_notice, text, _now + seconds)][-_MAX_NOTICES:]
    _next_notice += 1
    return _draw(player)


def ui_sound(player: Player, sound: str, seconds: float = 0) -> bool:
    """ui_sound plays the game's sound event sound, such as
    "UI.ItemDraft.Start", in player's game alone, once; seconds cuts it after
    that long, keeping only its start. It plays with the next screen the
    player reads, and not at all if the player reads it only after the mod's
    next few sounds."""
    global _next_cue
    view = _view(player)
    view.cues = [*view.cues, {"number": _next_cue, "sound": sound, "seconds": seconds}][-_MAX_CUES:]
    _next_cue += 1
    return _draw(player)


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
    view = _view(player)
    view.timelines = {
        **view.timelines,
        id: {
            "id": id,
            "run": _next_run,
            "clock": "game" if game_clock else "wall",
            "steps": [_wire_timeline_step(step) for step in steps],
        },
    }
    _next_run += 1
    return _draw(player)


def cancel_timeline(player: Player, id: str) -> bool:
    """cancel_timeline stops timeline id in player's interface, taking back
    its looks and playing none of its sounds still to come."""
    view = _view(player)
    if id not in view.timelines:
        return True
    view.timelines = {key: value for key, value in view.timelines.items() if key != id}
    return _draw(player)


def _act(player: Player, action: GameAction, phase: ActionPhase) -> None:
    """_act runs the handler of the game action the player used."""
    view = _views.get(player.slot)
    handler = None if view is None else view.actions.get(action)
    if handler is not None:
        handler(player, phase)


def _placed(event: UiPlacementEvent) -> None:
    """_placed runs the handler of the mod that follows the player's placement."""
    view = _views.get(event.player.slot)
    if view is not None and view.placement is not None:
        measured = {each.name: each.bounds for each in event.measured}
        view.placement(event.player, Placement(event.screen, event.hud, measured))


def _overlaid(player: Player, overlay: Overlay) -> None:
    """_overlaid runs the handler of the mod that follows the player's overlays."""
    view = _views.get(player.slot)
    if view is not None and view.overlay is not None:
        view.overlay(player, overlay)


def _press(player: Player, node: str, action: str = "") -> None:
    """_press runs the handler of the button the player pressed, or of the
    layout binding whose panel the action names."""
    # A click on the game's ability bar names its slot, which no button's id
    # does.
    bar = _ABILITY_BAR_NODE.fullmatch(node)
    if bar:
        view = _views.get(player.slot)
        if view is not None and view.bar is not None:
            view.bar(player, int(bar[1]))
        return
    screen = _screens.get(player.slot)
    key = f"{node} {action}" if action else node
    pressed = None if screen is None else screen.presses.get(key)
    if pressed is not None:
        pressed(player)


def _change(player: Player, node: str, value: str | float | bool | int | Wheel | RangeEvent | None) -> None:
    """_change runs the handler of the input the player changed, with its
    value as the host checked it."""
    screen = _screens.get(player.slot)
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
    for view in list(_views.values()):
        if not view.notices:
            continue
        view.notices = [notice for notice in view.notices if notice.until > _now]
        _draw(view.player)


@dataclass(frozen=True, slots=True)
class _Notice:
    """_Notice is one toast, shown until the game clock passes until."""

    id: int
    text: str
    until: float


@dataclass(slots=True)
class _View:
    """_View is what the mod shows one player: its interface and its
    notices."""

    player: Player
    root: Child = None
    hud: list[HudPart] = field(default_factory=list[HudPart])
    # cursor is true while the mod frees the player's mouse cursor.
    cursor: bool = False
    # asks counts the mod's calls that freed the cursor.
    asks: int = 0
    # routes maps each route's name to its value as JSON.
    routes: dict[str, str] = field(default_factory=dict[str, str])
    # cues are the last sounds played, which the renderer plays once each.
    cues: list[dict[str, Any]] = field(default_factory=list[dict[str, Any]])
    # timelines are the timelines the mod plays, by id.
    timelines: dict[str, dict[str, Any]] = field(default_factory=dict[str, dict[str, Any]])
    # bar takes clicks on the game's ability bar, while the mod asks for them.
    bar: AbilityBarHandler | None = None
    # actions takes each phase of the game actions the mod follows.
    actions: dict[GameAction, ActionHandler] = field(default_factory=dict[GameAction, ActionHandler])
    # overlay takes each stock overlay change, while the mod follows them.
    overlay: OverlayHandler | None = None
    # placement takes each placement report, while the mod follows placement.
    placement: PlacementHandler | None = None
    # hud_frame is true while the interface is drawn in the HUD's frame.
    hud_frame: bool = False
    # over_shop is true while the interface stays up over the stock shop.
    over_shop: bool = False
    # display is the abilities shown on Tab's rows and the ability bar.
    display: list[AbilityRow] = field(default_factory=list[AbilityRow])
    notices: list[_Notice] = field(default_factory=list[_Notice])
    # windows holds the window the player's screen shows of each list, by
    # the list's node id.
    windows: dict[str, _Window] = field(default_factory=dict[str, _Window])


# _views holds what the mod shows each player, by slot.
_views: dict[int, _View] = {}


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


# _NOTICE_TRANSITION, _NOTICE_ENTER and _NOTICE_EXIT slide a notice in from
# the left and fade it out when it expires.
_NOTICE_TRANSITION: Transition = {"seconds": 0.25, "easing": "out"}
_NOTICE_ENTER: Style = {"opacity": 0, "translate": (-16, 0)}
_NOTICE_EXIT: Style = {"opacity": 0}


def _view(player: Player) -> _View:
    """_view returns what the mod shows player, made empty the first time."""
    view = _views.get(player.slot)
    if view is None:
        view = _views[player.slot] = _View(player)
    return view


def _draw(player: Player) -> bool:
    """_draw sends what changed in player's interface and notices."""
    # Render the player's view and any notices against the last screen sent.
    view = _view(player)
    previous = _screens.get(player.slot)
    display = _display_rows(player, view.display)
    screen = _render(previous, view, display)

    # Send the change; a failed send means the player may have left, so send
    # the screen whole.
    change = _diff(previous, screen)
    if change is not None and not _send(player, change):
        screen = _render(None, view, display)
        if not _send(player, _diff(None, screen) or {}):
            _screens.pop(player.slot, None)
            return False

    # Keep the screen the player now holds, and drop the windows of the lists
    # it lost.
    _screens[player.slot] = screen
    view.windows = {id: window for id, window in view.windows.items() if id in screen.lists}
    return True


def _windowed(event: UiWindowEvent) -> None:
    """_windowed draws the window of a list a player's screen asks for."""
    slot = event.player.slot
    view, screen = _views.get(slot), _screens.get(slot)
    if view is None or screen is None or event.node not in screen.lists:
        return
    view.windows[event.node] = (event.first, min(event.count, _MAX_WINDOW), event.focus)
    _draw(view.player)


def _notices(stack: list[_Notice]) -> Element:
    """_notices stacks the notices at the lower left, newest at the bottom,
    clear of the game's health, weapon and spirit stats and the status icons
    above them."""
    # The stack fades with its last notice.
    return panel(
        style={
            "width": "fit",
            "height": "fit",
            "flow": "down",
            "horizontal_align": "left",
            "vertical_align": "bottom",
            "margin": (0, 0, 340, 24),
            "transition": _NOTICE_TRANSITION,
        },
        exit=_NOTICE_EXIT,
    )[
        [
            label(
                key=notice.id,
                style={
                    "horizontal_align": "left",
                    "margin": (4, 0, 0, 0),
                    "padding": (5, 10),
                    "background": "#101418d8",
                    "color": "#f2f2f2",
                    "font_size": 16,
                    "border_radius": 4,
                    "transition": _NOTICE_TRANSITION,
                },
                enter=_NOTICE_ENTER,
                exit=_NOTICE_EXIT,
            )[notice.text]
            for notice in stack
        ]
    ]


# _screens holds each player's interface by slot.
_screens: dict[int, _Screen] = {}


def _render(previous: _Screen | None, view: _View, display: list[dict[str, Any]]) -> _Screen:
    """_render lays the view out as nodes, keeping the ids of elements that
    stayed in place, beside a node for each route."""
    # The root is the full-screen panel the elements hang from, and it lists
    # the parts of the game's HUD to hide, whether the cursor is free, the
    # mod's sheets and its last sounds.
    layout = _Layout(previous, view.windows)
    root = (view.root, bool(view.notices) and _notices(view.notices))
    layout.add(
        {
            "id": "",
            "kind": "panel",
            "children": _place(layout, root, "/"),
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
        }
    )

    # A route's id holds a colon, which no element's id does.
    for name, data in view.routes.items():
        layout.add({"id": f"route:{name}", "kind": "route", "route": name, "data": data})
    return layout.screen


def _diff(previous: _Screen | None, following: _Screen) -> dict[str, Any] | None:
    """_diff returns the change from previous to following, or None when
    nothing changed."""
    before = {} if previous is None else previous.nodes
    changed = [node for id, (node, encoded) in following.nodes.items() if id not in before or before[id][1] != encoded]
    removed = [id for id in before if id not in following.nodes]
    if previous is not None and not changed and not removed:
        return None
    return {"reset": previous is None, "set": changed, "removed": removed}


def _send(player: Player, change: dict[str, Any]) -> bool:
    """_send asks the host to apply change to player's interface."""
    return _call("Ui", "UiRequest", {"player": player, "change": change}) is not None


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


# _ui_generations holds each occupied slot's connection generation from the last
# player list, to tell a new player in a slot from the one before.
_ui_generations: dict[int, int] = {}


def _forget(players: list[Connection]) -> None:
    """_forget drops the view and screen of each slot whose player left, or
    whose connection a new player took, so a new player starts from nothing."""
    global _ui_generations
    present = {connection.player.slot: connection.generation for connection in players}
    for slot, generation in _ui_generations.items():
        if present.get(slot) != generation:
            _views.pop(slot, None)
            _screens.pop(slot, None)
    _ui_generations = present


_watch_players(_forget)


@on_player_return
def _returned(returned: PlayerReturnedEvent) -> None:
    """_returned sends a returning player their whole interface, which their
    client lost while they were away."""
    slot = returned.connection.player.slot
    if slot in _views:
        _screens.pop(slot, None)
        _views[slot].windows.clear()
        _draw(_views[slot].player)
