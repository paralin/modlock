"""wire encodes what a mod gives an element, its style, its data and the names
in it, as the fields of the nodes a player's game draws."""

import json
import re
from collections.abc import Mapping
from typing import Any

from .element import js_text
from .types import Cycle, Edges, Gradient, Length, Shadow, Style, Transition


def to_json(value: object) -> str | None:
    """to_json encodes value as JSON.stringify does, or returns None for a value
    JSON cannot hold."""
    try:
        return json.dumps(value, separators=(",", ":"), ensure_ascii=False, allow_nan=False)
    except (TypeError, ValueError):
        return None


def base36(number: int) -> str:
    """base36 writes number in base 36, as JavaScript's toString(36)."""
    digits = "0123456789abcdefghijklmnopqrstuvwxyz"
    out = ""
    while True:
        number, digit = divmod(number, 36)
        out = digits[digit] + out
        if number == 0:
            return out


def item_id(name: str) -> int:
    """item_id names an item or ability the way the game does: the string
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


def classes(names: str | None) -> list[str] | None:
    """classes splits an element's class_ into its names, or None for
    none."""
    found = [name for name in (names or "").split(" ") if name != ""]
    return found or None


def variables(value: Mapping[str, str | float] | None) -> list[dict[str, str]] | None:
    """variables encodes a localized label's variables as text, one map
    entry each."""
    if not value:
        return None
    return [{"key": name, "value": js_text(filled)} for name, filled in value.items()]


def cycle(value: Cycle | None) -> dict[str, Any] | None:
    """cycle encodes a cycle."""
    if not value:
        return None
    return {"style": style(value["style"]), "seconds": value["seconds"], "count": value.get("count")}


# _ALIGNS maps each alignment to its wire value.
_ALIGNS = {"left": "start", "top": "start", "center": "center", "right": "end", "bottom": "end"}

# _EASINGS maps each easing to its wire value.
_EASINGS = {"out": "ease_out", "in": "ease_in", "in_out": "ease_in_out", "linear": "linear"}


def style(style: Style | None) -> dict[str, Any] | None:
    """style encodes style. Its other fields name their wire values as they
    are."""
    if style is None:
        return None
    overflow = style.get("overflow")
    return {
        "width": _length(style.get("width")),
        "height": _length(style.get("height")),
        "flow": style.get("flow"),
        "horizontal_align": _align(style.get("horizontal_align")),
        "vertical_align": _align(style.get("vertical_align")),
        "margin": _edges(style.get("margin")),
        "padding": _edges(style.get("padding")),
        "background": _color(style.get("background")),
        "color": _color(style.get("color")),
        "font_size": style.get("font_size"),
        "bold": style.get("bold"),
        "text_align": _align(style.get("text_align")),
        "border_radius": style.get("border_radius"),
        "opacity": style.get("opacity"),
        "face": style.get("face"),
        "uppercase": style.get("uppercase"),
        "letter_spacing": style.get("letter_spacing"),
        "shadow": style.get("shadow"),
        "border_width": style.get("border_width"),
        "border_color": _color(style.get("border_color")),
        "x": _length(style.get("x")),
        "y": _length(style.get("y")),
        "min_width": _length(style.get("min_width")),
        "max_width": _length(style.get("max_width")),
        "min_height": _length(style.get("min_height")),
        "max_height": _length(style.get("max_height")),
        "z_index": style.get("z_index"),
        "overflow_x": style.get("overflow_x", overflow),
        "overflow_y": style.get("overflow_y", overflow),
        "gradient": _gradient(style.get("gradient")),
        "box_shadow": _shadow(style.get("box_shadow")),
        "text_shadow": _shadow(style.get("text_shadow")),
        "tint": _color(style.get("tint")),
        "saturation": style.get("saturation"),
        "brightness": style.get("brightness"),
        "contrast": style.get("contrast"),
        "blur": style.get("blur"),
        "italic": style.get("italic"),
        "weight": style.get("weight"),
        "line_height": style.get("line_height"),
        "no_wrap": style.get("no_wrap"),
        "text_overflow": style.get("text_overflow"),
        "decoration": style.get("decoration"),
        "transform": _transform(style),
        "transition": _transition(style.get("transition")),
    }


def _align(value: str | None) -> str | None:
    """_align encodes an alignment."""
    return None if value is None else _ALIGNS[value]


def _gradient(value: Gradient | None) -> dict[str, Any] | None:
    """_gradient encodes a gradient, spacing colors without places evenly."""
    if value is None:
        return None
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


def _shadow(value: Shadow | None) -> dict[str, Any] | None:
    """_shadow encodes a shadow."""
    if value is None:
        return None
    return {
        "x": value.get("x"),
        "y": value.get("y"),
        "blur": value.get("blur"),
        "spread": value.get("spread"),
        "color": _color(value["color"]),
        "inset": value.get("inset"),
    }


def _transform(style: Style) -> dict[str, Any] | None:
    """_transform encodes a style's move, scale, turn and origin, or none."""
    translate = style.get("translate")
    scale = style.get("scale")
    rotate = style.get("rotate")
    origin = style.get("origin")
    if translate is None and scale is None and rotate is None and origin is None:
        return None
    scales = (scale, scale) if isinstance(scale, (int, float)) else scale
    return {
        "translate_x": None if translate is None else translate[0],
        "translate_y": None if translate is None else translate[1],
        "scale_x": None if scales is None else scales[0],
        "scale_y": None if scales is None else scales[1],
        "rotate": rotate,
        "origin_x": None if origin is None else origin[0],
        "origin_y": None if origin is None else origin[1],
    }


def _transition(value: float | Transition | None) -> dict[str, Any] | None:
    """_transition encodes a transition: seconds, or a Transition."""
    if value is None:
        return None
    if isinstance(value, (int, float)):
        return {"seconds": value}
    easing = value.get("easing")
    return {
        "seconds": value["seconds"],
        "delay": value.get("delay"),
        "easing": None if easing is None else _EASINGS[easing],
    }


def _length(value: Length | None) -> dict[str, Any] | None:
    """_length encodes a length as its case of the wire's Length."""
    if value is None:
        return None
    if isinstance(value, (int, float)):
        return {"pixels": value}
    if value == "fit":
        return {"fit_children": True}
    if value == "fill":
        return {"fill": 1}
    return {"percent": float(value.rstrip("%"))}


def _edges(value: Edges | None) -> dict[str, float] | None:
    """_edges encodes edges."""
    if value is None:
        return None
    if isinstance(value, (int, float)):
        return {"top": value, "right": value, "bottom": value, "left": value}
    if len(value) == 2:
        return {"top": value[0], "right": value[1], "bottom": value[0], "left": value[1]}
    return {"top": value[0], "right": value[1], "bottom": value[2], "left": value[3]}


# _HEX matches a color's hex digits.
_HEX = re.compile(r"[0-9a-fA-F]{6}([0-9a-fA-F]{2})?")


def color(value: str | None) -> int | None:
    """color encodes "#rrggbb" or "#rrggbbaa" as 0xRRGGBBAA."""
    return _color(value)


def _color(value: str | None) -> int | None:
    """_color encodes "#rrggbb" or "#rrggbbaa" as 0xRRGGBBAA."""
    digits = None if value is None else value.removeprefix("#")
    if not digits or not _HEX.fullmatch(digits):
        return None
    return int(digits + "ff" if len(digits) == 6 else digits, 16)
