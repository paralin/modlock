"""types holds the types of an interface: the style and the props each element
takes, and what its handlers receive. modlock.ui exports each of them."""

from collections.abc import Callable, Mapping, Sequence
from dataclasses import dataclass
from typing import Literal, NewType, NotRequired, Required, TypedDict

from .. import ActionPhase, Bounds, Overlay, Player, Wheel
from .element import Child, js_text
from .rows import Rows

# Percent is a length in percent of the parent, as pct makes it.
Percent = NewType("Percent", str)


def pct(value: float) -> Percent:
    """pct returns value percent of the parent as a length, such as pct(50)."""
    return Percent(f"{js_text(value)}%")


# Length is a size: pixels, a percent of the parent from pct, "fit" to size
# to the children, or "fill" to share the space left in the parent's flow.
type Length = float | Percent | Literal["fit", "fill"]

# Edges are distances in pixels: one for every side, (vertical, horizontal),
# or (top, right, bottom, left).
type Edges = float | tuple[float, float] | tuple[float, float, float, float]

# Overflow decides what happens to children that do not fit: "squish" shrinks
# them, "clip" cuts them off, "scroll" lets the player scroll to them, and
# "show" draws them outside the element.
type Overflow = Literal["squish", "clip", "scroll", "show"]


class Gradient(TypedDict, total=False):
    """Gradient blends colors across an element in place of its background.
    The colors run down by default; at places each color from 0 to 1, spaced
    evenly when unset."""

    shape: Literal["down", "right", "up", "left", "radial"]
    colors: Required[Sequence[str]]
    at: Sequence[float]


class Shadow(TypedDict, total=False):
    """Shadow is a soft shadow, offset by x and y and softened by blur, in
    pixels. Spread grows a box's shadow in pixels, or strengthens a text
    shadow, where 0 draws it at full strength; inset draws a box's shadow
    inside its edge."""

    x: float
    y: float
    blur: float
    spread: float
    color: Required[str]
    inset: bool


class Transition(TypedDict, total=False):
    """Transition animates each change of an element's style, and the move to
    its hover style and back, over seconds after delay. Easing is "out" unless
    set."""

    seconds: Required[float]
    delay: float
    easing: Literal["out", "in", "in_out", "linear"]


class Style(TypedDict, total=False):
    """Style lays out and paints an element. Colors are "#rrggbb" or
    "#rrggbbaa".

    min_width, max_width, min_height and max_height bound the element's size.
    flow places the children in a column or a row, or in columns or rows that
    wrap where one is full; unset stacks them. x and y place the element at an
    offset from its parent's top left corner, in pixels or a percent of the
    parent, outside the parent's flow. z_index draws the element above its
    siblings with a lower index. overflow decides what children that do not
    fit do, across and down; overflow_x and overflow_y set it for one
    direction. opacity fades the element and its children, from 0 to 1.

    face is one of the game's typefaces: "body" its text, "block" the capitals
    of its clock and titles, "serif" its menus. uppercase sets the text in
    capitals, letter_spacing widens the space between letters in pixels, and
    shadow draws a soft drop shadow under the text, to read over the world;
    text_shadow draws this shadow in place of shadow's. border_width and
    border_color draw a line around the element's edge; it shows only when
    both are set. gradient fills the element in place of its background, and
    box_shadow draws a shadow around or inside its box. tint washes the
    element and its children with a color, recoloring a white icon;
    saturation, brightness and contrast scale the colors, where 1 leaves
    them; blur blurs by a radius in pixels. weight sets the text's weight in
    place of bold, line_height is the height of each line in pixels, no_wrap
    keeps the text on one line, and text_overflow ends text that does not fit
    with an "ellipsis", "shrink"s it until it fits, or "clip"s it.
    decoration draws a line under or through the text.

    translate moves the element as drawn by (x, y) pixels, scale scales it by
    one factor or (x, y), rotate turns it clockwise in degrees, and origin is
    the point it scales and turns about, as (x, y) percents of its size;
    unset is its center. transition animates each change of the style:
    seconds, or a Transition. Animate transform, opacity and colors; size and
    placement animate too, but move the element's neighbors each frame."""

    width: Length
    height: Length
    min_width: Length
    max_width: Length
    min_height: Length
    max_height: Length
    flow: Literal["down", "right", "down_wrap", "right_wrap"]
    x: float | Percent
    y: float | Percent
    z_index: int
    overflow: Overflow
    overflow_x: Overflow
    overflow_y: Overflow
    horizontal_align: Literal["left", "center", "right"]
    vertical_align: Literal["top", "center", "bottom"]
    margin: Edges
    padding: Edges
    background: str
    color: str
    font_size: float
    bold: bool
    text_align: Literal["left", "center", "right"]
    border_radius: float
    opacity: float
    face: Literal["body", "block", "serif"]
    uppercase: bool
    letter_spacing: float
    shadow: bool
    text_shadow: Shadow
    border_width: float
    border_color: str
    gradient: Gradient
    box_shadow: Shadow
    tint: str
    saturation: float
    brightness: float
    contrast: float
    blur: float
    italic: bool
    weight: Literal["thin", "light", "normal", "medium", "semi_bold", "bold", "black"]
    line_height: float
    no_wrap: bool
    text_overflow: Literal["ellipsis", "shrink", "clip"]
    decoration: Literal["underline", "strike"]
    translate: tuple[float, float]
    scale: float | tuple[float, float]
    rotate: float
    origin: tuple[float, float]
    transition: float | Transition


# HudPart is a part of the game's own HUD: "level_up" the notice for each
# boon, ability point and power increase, "own_health" the player's health bar
# with its shields and regeneration, "top_bar" the bar of team scores,
# portraits and clock across the top, "ammo" the clip ring, count and ammo
# warnings at the crosshair, "souls" the souls and level readout, "minimap"
# the minimap with its hints and district name, "abilities" the ability and
# active item bar, "status" the game's mark in the top-left corner, "stats"
# the weapon, spirit and vitality stats at the lower left, "hero_picker" the
# screen a player without a hero picks one on, "broker_countdown" the
# countdown in the Broker's window, "minimap_players" every player's icon on
# the minimap, the player's own included, "inventory" the purchased items
# beside the stats, "crosshair" the crosshair with its clip ring, ammo count
# and stamina pips, "cast_failed" the notice of an ability the player could
# not cast, "event_indicators" the icons and numbers the game floats at each
# event that affects the player, "status_indicators" only those that name a
# crowd control status, such as a stun, "kill_feed" the feed of kills and
# other match events, "objectives" the health of each team's objectives,
# "hints" the game's tips beside the crosshair, "offscreen_attackers" the
# markers at the screen's edge that point to an enemy out of view,
# "damaged_target" the badge and health bar of the enemy the player last hurt,
# "damage_report" the report of damage taken and dealt after a death,
# "testing_tools" the sandbox's test tools panel, "playtest_notice" the notice
# over a playtest build's HUD, "shop_prompt" the shop's sign and prompt while
# the player stands at a shop, "unit_markers" the markers with a distance over
# players and other units, "flex_slot_notice" the notice that a flex item slot
# unlocked, "ability_reminders" the reminders under the abilities to hold a
# key to unlock or upgrade one, "quickbuy" the bar of the next items the
# player marked to buy, beside the items, and "all" the whole HUD but the
# mods' own interfaces, the game's tooltips and its chat, for a screen that
# takes the player's whole view. Whatever a part does not name stays.
type HudPart = Literal[
    "level_up",
    "own_health",
    "top_bar",
    "ammo",
    "souls",
    "minimap",
    "abilities",
    "status",
    "stats",
    "hero_picker",
    "broker_countdown",
    "minimap_players",
    "inventory",
    "crosshair",
    "cast_failed",
    "event_indicators",
    "status_indicators",
    "kill_feed",
    "objectives",
    "hints",
    "offscreen_attackers",
    "damaged_target",
    "damage_report",
    "testing_tools",
    "playtest_notice",
    "shop_prompt",
    "unit_markers",
    "flex_slot_notice",
    "ability_reminders",
    "quickbuy",
    "all",
]

# Scaling fits a picture into its element's box: "fit" shows it whole, "cover"
# fills the box and crops, "stretch" fills the box and stretches, "fit_width"
# and "fit_height" fit one side, and "none" draws it at its own size.
type Scaling = Literal["fit", "cover", "stretch", "fit_width", "fit_height", "none"]

# HeroLook is one of the game's pictures of a hero: "small" the square
# portrait of the kill feed, "card" the hero picker's tall card, "icon" the
# round icon, "vertical" the hero grid's narrow portrait, "top_bar" the top
# bar's portrait and "minimap" the minimap icon.
type HeroLook = Literal["small", "card", "icon", "vertical", "top_bar", "minimap"]


class TimelineStep(TypedDict, total=False):
    """TimelineStep is one moment of a timeline, at seconds from its start, 0
    to 60. From then on the elements whose measure the step names take its
    look: class_ adds classes from the mod's sheets, separated by spaces, and
    style is laid over each element's own, setting, as a hover does, only
    what the element's style sets or what has a resting value. A step's look
    replaces the look an earlier step gave the same measure. sound plays the
    game's sound event, cut after seconds unless seconds is zero."""

    at: Required[float]
    measure: str
    class_: str
    style: Style
    sound: str
    seconds: float


class AbilityTip(TypedDict):
    """AbilityTip is the game's own window for an ability, in the player's
    language: name is the ability's class name, such as "ability_bebop_hook",
    and player is whose hero the window reads its numbers from, a hero that
    stands on the map, such as a bot that plays it."""

    name: str
    player: Player


class Cycle(TypedDict):
    """Cycle swings an element from its style to style and back, each way
    taking seconds, count times or, without a count, while it shows."""

    style: Style
    seconds: float
    count: NotRequired[int]


class ElementProps(TypedDict, total=False):
    """ElementProps are the props every drawn element takes. A handler prop,
    such as on_press, may be None for none. key names the
    element among its siblings in a list, so it keeps its panel as the list
    changes. class_ names the element's classes in the mod's sheets, separated
    by spaces. hover is the style drawn over style while the pointer is over
    the element; tooltip is the text the game's tooltip shows then, item names
    an item by class name, such as "upgrade_ability_power_shard", whose shop
    card shows instead, ability names an ability whose window shows instead of
    either, and hover_sound is the game's sound event played as the pointer
    enters, such as "UI.MainMenu.Hover". An element with any of them takes the
    pointer, so the game behind it does not. measure names the element in the
    placement reports of follow_placement. enter is the style the element's
    panel starts from when it first shows, exit the style it eases to as it
    leaves, and cycle swings it to another style and back while it shows."""

    key: str | int
    class_: str
    style: Style
    hover: Style
    tooltip: str
    item: str
    ability: AbilityTip
    hover_sound: str
    measure: str
    enter: Style
    exit: Style
    cycle: Cycle


class LabelProps(ElementProps, total=False):
    """LabelProps show text: the label's text children, joined, or the game's
    text for token in the player's language, with each {s:name} place in it
    filled from variables."""

    token: str
    variables: Mapping[str, str | float]


class AvatarProps(ElementProps, total=False):
    """AvatarProps show the Steam picture of the player with steam_id."""

    steam_id: Required[int]


class InputProps(ElementProps, total=False):
    """InputProps are the props every input takes. A disabled input takes no
    changes."""

    disabled: bool


class EntryProps(InputProps, total=False):
    """EntryProps make a box the player types a line into: value is its text,
    placeholder the faint text it shows empty, and max_length its limit in
    characters, 100 unless set, and at most 240 bytes of text."""

    value: str
    placeholder: str
    max_length: int
    on_change: Callable[[Player, str], object] | None


class SliderProps(InputProps, total=False):
    """SliderProps make a bar the player drags to a number from min to max, 0
    to 1 unless set, stopping at each step when step is set. on_wheel receives
    one wheel step and its pointer anchor while enabled."""

    value: float
    min: float
    max: float
    step: float
    on_change: Callable[[Player, float], object] | None
    on_wheel: Callable[[Player, Wheel], object] | None


class RangeHandle(TypedDict):
    """RangeHandle is one handle of a range: its name, 1 to 64 letters,
    digits, '_', '-' or '.', distinct within the range, and its value."""

    name: str
    value: float


class RangeProps(InputProps, total=False):
    """RangeProps make a track with one to eight handles the player drags,
    in order, each a number from min to max, 0 to 1 unless set, stopping at
    each step when step is set. A handle stops at its neighbors. While the
    player holds a handle a redraw leaves the handles where the player has
    them. Left and right step the active handle from the keyboard or a
    controller, confirm makes the next handle active, and each step reports
    every value at once, as a release. Changing the handles' names draws a
    new range."""

    handles: Required[Sequence[RangeHandle]]
    min: float
    max: float
    step: float
    on_change: Callable[[Player, list[float]], object] | None
    on_hold: Callable[[Player, str, ActionPhase], object] | None
    on_move: Callable[[Player, list[float]], object] | None


class ListProps(ElementProps, total=False):
    """ListProps make a list that scrolls its rows, drawing only those in
    view. row_height is each row's height in pixels, from 1 to 1000, and row
    the template each row is drawn from: a panel, label or image holding at
    most fifteen more, with no buttons or inputs. rows are the list's Rows.
    The mod holds the rows, and the list's node carries only the window of
    them the player's screen shows, which the screen asks for as the player
    scrolls, so a list of ten thousand rows costs a draw what a list of a
    hundred does.

    The player focuses a row with the arrow keys or the controller, and
    chooses it with Enter, the controller's confirm or a click, which calls
    on_change with the row's key. The focus stays on its row as rows come and
    go. The mod keeps the chosen row and draws it back as selected, which
    shows while its row is in the list. focus_style and selected_style paint
    the focused and the selected row over the row's own style."""

    row_height: Required[float]
    row: Required[Child]
    rows: Required[Rows]
    selected: str
    focus_style: Style
    selected_style: Style
    on_change: Callable[[Player, str], object] | None


class ToggleProps(InputProps, total=False):
    """ToggleProps make a box the player checks, labeled by its text
    children."""

    on: bool
    on_change: Callable[[Player, bool], object] | None


class DropdownProps(InputProps, total=False):
    """DropdownProps let the player pick one of options; selected is its
    index."""

    options: Required[Sequence[str]]
    selected: int
    on_change: Callable[[Player, int], object] | None


class ImageProps(ElementProps, total=False):
    """ImageProps show an image from the game's content, such as
    "file://{images}/hud/icon.png"."""

    src: Required[str]
    scaling: Scaling


class HeroProps(ElementProps, total=False):
    """HeroProps show a picture of hero, by the game's hero id."""

    hero: Required[int]
    look: HeroLook
    scaling: Scaling


class ButtonProps(ElementProps, total=False):
    """ButtonProps make a button, which holds its children and calls on_press
    with the player who pressed it. Players press buttons while they have a
    cursor. sound is the game's sound event the press plays, such as
    "UI.MainMenu.Activate", and a disabled button takes no presses."""

    sound: str
    disabled: bool
    on_press: Callable[[Player], object] | None


class LayoutProps(TypedDict, total=False):
    """LayoutProps load a layout from the mod's content addon: src is its path
    there, such as "shop.xml", and data is the JSON value its script reads
    with Modlock.data. measure names the layout in the placement reports of
    follow_placement.

    bindings name panels of the layout by id and set each one's text,
    visibility, classes, style or image, or take its presses, while the layout keeps its own fonts,
    art and localization. A property a binding leaves unset keeps the
    layout's own value. A layout with bindings takes presses only from its
    bindings that have on_press."""

    key: str | int
    class_: str
    style: Style
    src: Required[str]
    data: object
    measure: str
    bindings: Mapping[str, "Binding"]


class Binding(TypedDict, total=False):
    """Binding sets one named panel of a layout: text replaces its text, or
    token with the game's text for it in the player's language, each {s:name}
    place filled from variables. visible shows or hides it, class_ adds
    classes from the layout's sheets, and style sets its inline style. A
    property the binding drops returns to the author's value, except src,
    which sets an image's picture from the game's content and stays until the
    layout loads again, since the game cannot read a picture back. on_press
    runs with the player who pressed it."""

    text: str
    token: str
    variables: Mapping[str, str | float]
    visible: bool
    class_: str
    style: Style
    src: str
    on_press: Callable[[Player], object] | None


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


class MinimapBounds(TypedDict):
    """MinimapBounds maps world x and y coordinates to the minimap's edges."""

    min_x: float
    min_y: float
    max_x: float
    max_y: float


class MinimapMarker(TypedDict, total=False):
    """MinimapMarker places an icon or colored dot at a world position on the
    game's minimap."""

    id: Required[str]
    x: Required[float]
    y: Required[float]
    image: str
    color: str
    size: float
    z_index: int


class TopBarBadge(TypedDict, total=False):
    """TopBarBadge places an icon, dot or short label on a player's portrait in
    the game's top bar."""

    image: str
    color: str
    text: str
    size: float


class TopBarRow(TypedDict, total=False):
    """TopBarRow overrides one player's portrait or adds a badge on the game's
    top bar."""

    player: Required[Player]
    portrait: str
    badge: TopBarBadge
    badges: Sequence[TopBarBadge]


class ItemDisplayOverride(TypedDict, total=False):
    """ItemDisplayOverride replaces one base game item's icon, title or
    description in the HUD, Tab scoreboard and item tooltip."""

    item: Required[str]
    css_class: str
    image: str
    name: str
    description: str
    hide_tier: bool
    hide_price: bool
