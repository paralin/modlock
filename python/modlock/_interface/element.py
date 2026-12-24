"""element holds the elements a component returns, which a draw then lays
out."""

from collections.abc import Callable, Iterable, Mapping
from typing import Any

# FRAGMENT is the kind of a component's element.
FRAGMENT = "fragment"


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
        self._key = None if key is None else js_text(key)
        self._children: Child = freeze(children)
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


def freeze(child: Child) -> Child:
    """freeze turns every iterable in child into a tuple, so a generator lays
    out again on each draw."""
    if child is None or isinstance(child, (Element, str, int, float, bool)):
        return child
    return tuple(freeze(item) for item in child)


def js_text(value: str | float) -> str:
    """js_text writes value as JavaScript's String does, so 3.0 reads 3."""
    if isinstance(value, float) and value.is_integer() and abs(value) < 1e21:
        return str(int(value))
    return str(value)
