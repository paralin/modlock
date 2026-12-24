@dataclass(slots=True)
class _Screen:
    """_Screen is what one player's interface holds, as the host last
    accepted it."""

    # nodes maps each node's id to the node and its encoding, to find what
    # changed.
    nodes: dict[str, tuple[dict[str, Any], bytes]] = field(default_factory=dict[str, tuple[dict[str, Any], bytes]])
    # ids maps each element's place in the tree to its node's id. A place is
    # its parent's place, then "/" for the children, ",index" or ",=key" in a
    # list, and ">" for what a component returned.
    ids: dict[str, str] = field(default_factory=dict[str, str])
    # presses maps each button's id, and each layout binding's layout id and
    # panel, to its handler.
    presses: dict[str, Callable[[Player], object]] = field(default_factory=dict[str, Callable[[Player], object]])
    # changes maps each input's id to its handler.
    changes: dict[str, Callable[[Player, Any], object]] = field(default_factory=dict[str, Callable[[Player, Any], object]])
    # holds maps each enabled range's id to its handler of a hold.
    holds: dict[str, Callable[[Player, RangeEvent], object]] = field(default_factory=dict[str, Callable[[Player, RangeEvent], object]])
    # wheels holds only the enabled sliders that opted in to wheel events.
    wheels: dict[str, Callable[[Player, Wheel], object]] = field(default_factory=dict[str, Callable[[Player, Wheel], object]])
    # lists holds the id of each list the screen holds.
    lists: set[str] = field(default_factory=set[str])
    # next numbers the next new node, so an id is never reused.
    next: int = 0


class _Layout:
    """_Layout holds one screen while _place lays it out."""

    __slots__ = ("screen", "windows", "_previous")

    def __init__(self, previous: _Screen | None, windows: Mapping[str, _Window] | None = None) -> None:
        """The layout continues previous's id counter and keeps its ids, and
        fills each list with the player's window of it in windows."""
        self._previous = previous
        self.screen = _Screen(next=0 if previous is None else previous.next)
        self.windows = windows or {}

    def add(self, node: dict[str, Any]) -> None:
        """add records a node with its encoding."""
        self.screen.nodes[node["id"]] = (node, wire.encode(_SCHEMA, "Node", node))

    def id(self, place: str) -> str:
        """id returns the node id for the element at place."""
        found = None if self._previous is None else self._previous.ids.get(place)
        if found is None:
            found = _base36(self.screen.next)
            self.screen.next += 1
        self.screen.ids[place] = found
        return found


def _base36(number: int) -> str:
    """_base36 writes number in base 36, as JavaScript's toString(36)."""
    digits = "0123456789abcdefghijklmnopqrstuvwxyz"
    out = ""
    while True:
        number, digit = divmod(number, 36)
        out = digits[digit] + out
        if number == 0:
            return out


def _place(layout: _Layout, child: Child, at: str) -> list[str]:
    """_place lays out child at place at in layout and returns its nodes'
    ids."""
    # Lay out empty values, lists, text, and the fragments components return.
    if child is None or isinstance(child, bool):
        return []
    if isinstance(child, (str, int, float)):
        label_id = layout.id(at)
        layout.add({"id": label_id, "kind": "label", "text": _js_text(child)})
        return [label_id]
    if not isinstance(child, Element):
        ids: list[str] = []
        for index, item in enumerate(child):
            key = item._key if isinstance(item, Element) else None
            ids += _place(layout, item, f"{at},{index}" if key is None else f"{at},={key}")
        return ids
    if child._kind == _FRAGMENT:
        render = child._render
        children = child._children
        return _place(layout, children if render is None else render(children), f"{at}>")

    # Fill the fields every element takes, then its type's own.
    kind, props, children = child._kind, child._props, child._children
    node = _shared_node(layout.id(at), props)
    _draw_own(node, kind, props, children, layout.screen)

    # Add what the tree holds: the elements inside, a list's rows, and a
    # layout's bindings.
    if kind in _HOLDS_NODES:
        node["children"] = _place(layout, children, f"{at}/")
    elif kind == "list":
        window = layout.windows.get(node["id"], _DEFAULT_WINDOW)
        node["list"]["row"] = _template(props.get("row"))
        node["list"] |= _fill_list(props.get("rows") or Rows(), window, props.get("selected"))
        layout.screen.lists.add(node["id"])
    elif kind == "layout":
        node["bindings"] = _bindings(layout.screen, node["id"], props.get("bindings") or {})
    layout.add(node)
    return [node["id"]]


def _template(row: Child) -> list[dict[str, Any]]:
    """_template lays row out as a list's row template: its own nodes, the
    root named ""."""
    own = _Layout(None)
    top = _place(own, row, "")
    if len(top) != 1:
        return []
    nodes = [node for node, _ in own.screen.nodes.values()]
    for node in nodes:
        if node["id"] == top[0]:
            node["id"] = ""
    return nodes


def _bindings(screen: _Screen, node: str, bindings: Mapping[str, Binding]) -> list[dict[str, Any]]:
    """_bindings encodes a layout's bindings in panel order, and keeps each
    binding's press handler in screen under the layout's id and its panel."""
    for panel, binding in bindings.items():
        on_press = binding.get("on_press")
        if on_press is not None:
            screen.presses[f"{node} {panel}"] = on_press
    return [{**_wire_binding(bindings[panel]), "panel": panel} for panel in sorted(bindings)]
