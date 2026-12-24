"""place lays the elements a mod draws out as the nodes a player's game draws.
A node keeps its id while its element keeps its place in the tree, and the
screen keeps the handlers the mod gave each node."""

from collections.abc import Callable, Mapping
from dataclasses import dataclass, field
from typing import Any

from .. import (
    _SCHEMA,  # pyright: ignore[reportPrivateUsage]
    ActionPhase,
    Player,
    RangeEvent,
    Wheel,
)
from .. import wire as codec
from . import wire
from .element import FRAGMENT, Child, Element, js_text
from .rows import DEFAULT_WINDOW, Rows, fill
from .types import AbilityTip, Binding


@dataclass(slots=True)
class Screen:
    """Screen is what one player's interface holds, as the host last
    accepted it."""

    # nodes maps each node's id to the node and its encoding, to find what
    # changed.
    nodes: dict[str, tuple[dict[str, Any], bytes]] = field(
        default_factory=lambda: dict[str, tuple[dict[str, Any], bytes]]()
    )
    # ids maps each element's place in the tree to its node's id. A place is
    # its parent's place, then "/" for the children, ",index" or ",=key" in a
    # list, and ">" for what a component returned.
    ids: dict[str, str] = field(default_factory=lambda: dict[str, str]())
    # presses maps each button's id, and each layout binding's layout id and
    # panel, to its handler.
    presses: dict[str, Callable[[Player], object]] = field(
        default_factory=lambda: dict[str, Callable[[Player], object]]()
    )
    # changes maps each input's id to its handler.
    changes: dict[str, Callable[[Player, Any], object]] = field(
        default_factory=lambda: dict[str, Callable[[Player, Any], object]]()
    )
    # holds maps each enabled range's id to its handler of a hold.
    holds: dict[str, Callable[[Player, RangeEvent], object]] = field(
        default_factory=lambda: dict[str, Callable[[Player, RangeEvent], object]]()
    )
    # wheels holds only the enabled sliders that opted in to wheel events.
    wheels: dict[str, Callable[[Player, Wheel], object]] = field(
        default_factory=lambda: dict[str, Callable[[Player, Wheel], object]]()
    )
    # lists holds the id of each list the screen holds.
    lists: set[str] = field(default_factory=lambda: set[str]())
    # next numbers the next new node, so an id is never reused.
    next: int = 0


class Layout:
    """Layout holds one screen while place lays it out."""

    __slots__ = ("screen", "windows", "_previous")

    def __init__(self, previous: Screen | None, windows: Mapping[str, tuple[int, int, str]] | None = None) -> None:
        """The layout continues previous's id counter and keeps its ids, and
        fills each list with the player's window of it in windows."""
        self._previous = previous
        self.screen = Screen(next=0 if previous is None else previous.next)
        self.windows = windows or {}

    def add(self, node: dict[str, Any]) -> None:
        """add records a node with its encoding."""
        self.screen.nodes[node["id"]] = (node, codec.encode(_SCHEMA, "Node", node))

    def id(self, place: str) -> str:
        """id returns the node id for the element at place."""
        found = None if self._previous is None else self._previous.ids.get(place)
        if found is None:
            found = wire.base36(self.screen.next)
            self.screen.next += 1
        self.screen.ids[place] = found
        return found


def place(layout: Layout, child: Child, at: str) -> list[str]:
    """place lays out child at place at in layout and returns its nodes'
    ids."""
    # Lay out empty values, lists, text, and the fragments components return.
    if child is None or isinstance(child, bool):
        return []
    if isinstance(child, (str, int, float)):
        node = {"id": layout.id(at), "kind": "label", "text": js_text(child)}
        layout.add(node)
        return [node["id"]]
    if not isinstance(child, Element):
        ids: list[str] = []
        for index, item in enumerate(child):
            key = item._key if isinstance(item, Element) else None  # pyright: ignore[reportPrivateUsage]
            ids += place(layout, item, f"{at},{index}" if key is None else f"{at},={key}")
        return ids
    if child._kind == FRAGMENT:  # pyright: ignore[reportPrivateUsage]
        render = child._render  # pyright: ignore[reportPrivateUsage]
        children = child._children  # pyright: ignore[reportPrivateUsage]
        return place(layout, children if render is None else render(children), f"{at}>")

    # Draw an element: the props every element takes, then its kind's own.
    node = _common(layout.id(at), child._props)  # pyright: ignore[reportPrivateUsage]
    _draw(layout, node, child, at)
    layout.add(node)
    return [node["id"]]


def _common(id: str, props: Mapping[str, Any]) -> dict[str, Any]:
    """_common encodes the props every element takes, in a new node."""
    ability: AbilityTip | None = props.get("ability")
    return {
        "id": id,
        "style": wire.style(props.get("style")),
        "hover": wire.style(props.get("hover")),
        "tooltip": props.get("tooltip"),
        "item": wire.item_id(props["item"]) if props.get("item") else None,
        "ability": wire.item_id(ability["name"]) if ability and ability["name"] else None,
        "ability_player": ability["player"].slot if ability and ability["name"] else None,
        "hover_sound": props.get("hover_sound"),
        "measure": props.get("measure"),
        "enter": wire.style(props.get("enter")),
        "exit": wire.style(props.get("exit")),
        "cycle": wire.cycle(props.get("cycle")),
        "classes": wire.classes(props.get("class_")),
    }


def _draw(layout: Layout, node: dict[str, Any], child: Element, at: str) -> None:
    """_draw fills node with the kind of child, which is at place at, and the
    props of that kind, and lays out what it holds."""
    kind = child._kind  # pyright: ignore[reportPrivateUsage]
    props = child._props  # pyright: ignore[reportPrivateUsage]
    children = child._children  # pyright: ignore[reportPrivateUsage]
    match kind:
        case "label":
            node["kind"] = "label"
            node["text"] = _text(children)
            node["token"] = props.get("token")
            node["variables"] = wire.variables(props.get("variables"))
        case "avatar":
            node["kind"] = "avatar"
            node["steam_id"] = props.get("steam_id")
        case "entry" | "slider" | "range" | "toggle" | "dropdown":
            _input(layout, node, kind, props, children)
        case "image":
            node["kind"] = "image"
            node["image"] = props.get("src", "")
            node["scaling"] = props.get("scaling")
        case "hero":
            node["kind"] = "hero_image"
            node["hero"] = props.get("hero")
            node["hero_look"] = props.get("look")
            node["scaling"] = props.get("scaling")
        case "button":
            node["kind"] = "button"
            node["sound"] = props.get("sound")
            node["disabled"] = props.get("disabled")
            # A disabled button's press runs nothing, whoever sends it.
            on_press = props.get("on_press")
            if on_press is not None and not props.get("disabled"):
                layout.screen.presses[node["id"]] = on_press
            node["children"] = place(layout, children, f"{at}/")
        case "list":
            node["kind"] = "list"
            node["list"] = {
                "row_height": props.get("row_height"),
                "row": _template(props.get("row")),
                "focus_style": wire.style(props.get("focus_style")),
                "selected_style": wire.style(props.get("selected_style")),
                **fill(
                    props.get("rows") or Rows(),
                    layout.windows.get(node["id"], DEFAULT_WINDOW),
                    props.get("selected"),
                ),
            }
            on_change = props.get("on_change")
            if on_change is not None:
                layout.screen.changes[node["id"]] = on_change
            layout.screen.lists.add(node["id"])
        case "layout":
            node["kind"] = "layout"
            node["layout"] = props.get("src", "")
            data = props.get("data")
            node["data"] = "" if data is None else (wire.to_json(data) or "")
            node["bindings"] = _bindings(layout, node["id"], props.get("bindings"))
        case _:
            node["kind"] = "panel"
            node["children"] = place(layout, children, f"{at}/")


def _template(row: Child) -> list[dict[str, Any]]:
    """_template lays row out as a list's row template: its own nodes, the
    root named ""."""
    own = Layout(None)
    top = place(own, row, "")
    if len(top) != 1:
        return []
    nodes = [node for node, _ in own.screen.nodes.values()]
    for node in nodes:
        if node["id"] == top[0]:
            node["id"] = ""
    return nodes


def _bindings(layout: Layout, node: str, bindings: Mapping[str, Binding] | None) -> list[dict[str, Any]] | None:
    """_bindings encodes a layout's bindings in panel order, and keeps each
    binding's press handler under the layout's id and its panel."""
    if not bindings:
        return None
    out: list[dict[str, Any]] = []
    for panel in sorted(bindings):
        binding = bindings[panel]
        on_press = binding.get("on_press")
        if on_press is not None:
            layout.screen.presses[f"{node} {panel}"] = on_press
        out.append(
            {
                "panel": panel,
                "text": binding.get("text"),
                "token": binding.get("token"),
                "variables": wire.variables(binding.get("variables")),
                "visible": binding.get("visible"),
                "classes": wire.classes(binding.get("class_")),
                "style": wire.style(binding.get("style")),
                "image": binding.get("src"),
                "press": on_press is not None,
            }
        )
    return out


def _input(layout: Layout, node: dict[str, Any], kind: str, props: Mapping[str, Any], children: Child) -> None:
    """_input lays out an input of kind from props in node. The node holds
    its control under the case's own name, which the encoder needs because
    every case is a message."""
    # A disabled input's change runs nothing, whoever sends it.
    node["kind"] = "input"
    disabled = props.get("disabled")
    node["disabled"] = disabled
    on_change = props.get("on_change")
    if on_change is not None and not disabled and kind != "range":
        layout.screen.changes[node["id"]] = on_change

    # Each control carries its value and its bounds.
    match kind:
        case "entry":
            node["text_entry"] = {
                "text": str(props.get("value") or ""),
                "placeholder": props.get("placeholder"),
                "max_length": props.get("max_length"),
            }
        case "slider":
            on_wheel = props.get("on_wheel")
            if on_wheel is not None and not disabled:
                layout.screen.wheels[node["id"]] = on_wheel
            node["slider"] = {
                "value": float(props.get("value") or 0),
                "min": props.get("min"),
                "max": props.get("max"),
                "step": props.get("step"),
                "wheel": on_wheel is not None and not disabled,
            }
        case "range":
            on_hold = props.get("on_hold")
            on_move = props.get("on_move")
            if (on_change is not None or on_hold is not None or on_move is not None) and not disabled:
                layout.screen.holds[node["id"]] = _hold(on_change, on_hold, on_move)
            node["range"] = {
                "handles": [
                    {"name": handle["name"], "value": float(handle.get("value") or 0)}
                    for handle in props.get("handles", ())
                ],
                "min": props.get("min"),
                "max": props.get("max"),
                "step": props.get("step"),
            }
        case "toggle":
            node["text"] = _text(children)
            node["toggle"] = {"on": props.get("on")}
        case _:
            node["dropdown"] = {"options": list(props.get("options", ())), "selected": props.get("selected")}


def _hold(
    on_change: Callable[[Player, list[float]], object] | None,
    on_hold: Callable[[Player, str, ActionPhase], object] | None,
    on_move: Callable[[Player, list[float]], object] | None,
) -> Callable[[Player, RangeEvent], object]:
    """_hold passes a move's values to on_move, each other phase of a range's
    hold to on_hold, and a release's values to on_change."""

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


def _text(children: Child) -> str:
    """_text joins a label's text children."""
    if children is None or isinstance(children, (bool, Element)):
        return ""
    if isinstance(children, (str, int, float)):
        return js_text(children)
    return "".join(_text(child) for child in children)
