"""rows orders the rows of a list and picks the window of them that a player's
screen shows, since a list may hold far more rows than an interface may hold
nodes."""

from collections.abc import Iterable, Mapping
from typing import Any, NotRequired, TypedDict


class ListRow(TypedDict):
    """ListRow is one row of a list: its key, 1 to 64 bytes, the rank and
    sort text that order the rows, least rank first, then by key, and the
    fields its template's "{field}" names show, at most
    sixteen, each named by letters, digits and '_'."""

    key: str
    rank: NotRequired[float]
    sort: NotRequired[str]
    fields: NotRequired[Mapping[str, str]]


class Rows:
    """Rows are a list's rows in order, by rank, then sort, then key, keeping
    the last row of each key. Rows already in that order with no key twice
    are kept as they are, so ordering them costs one pass. A Rows does not
    change: drawing the same Rows again costs the list's window, and a mod
    changes a list's rows by drawing it with new Rows. The host takes at most
    20,000 rows in a list."""

    __slots__ = ("_at", "_order")

    def __init__(self, rows: Iterable[ListRow] = ()) -> None:
        """Rows orders rows."""
        # Index the keys, noting whether the rows are in order with no key
        # twice.
        source = list(rows)
        at: dict[str, int] = {}
        ordered = True
        for i, row in enumerate(source):
            if row["key"] in at or (i > 0 and _row_order(source[i - 1]) > _row_order(row)):
                ordered = False
            at[row["key"]] = i

        # Otherwise keep each key's last row, in order.
        if not ordered:
            source = sorted((source[i] for i in at.values()), key=_row_order)
            at = {row["key"]: i for i, row in enumerate(source)}
        self._order = source
        self._at = at

    def __len__(self) -> int:
        """len returns how many rows there are."""
        return len(self._order)


def _row_order(row: ListRow) -> tuple[float, str, str]:
    """_row_order is what orders a row: its rank, then sort, then key."""
    return (row.get("rank", 0), row.get("sort", ""), row["key"])


# DEFAULT_WINDOW is what a list shows before the screen asks for a window:
# the place of the first row, how many, and the key of the row with the
# focus.
DEFAULT_WINDOW = (0, 50, "")

# MAX_WINDOW is the most rows a window holds.
MAX_WINDOW = 256


def fill(rows: Rows, window: tuple[int, int, str], selected: str | None) -> dict[str, Any]:
    """fill returns the window of a list's rows as the list node's
    fields: the window moved back to end at the last row, the list's total,
    the focused key with its place while the list holds it, and the selected
    key only while the list holds it."""
    first, count, focus = window
    order, at = rows._order, rows._at  # pyright: ignore[reportPrivateUsage]
    total = len(order)
    count = min(count, MAX_WINDOW, total)
    first = min(first, total - count)
    wire_rows: list[dict[str, Any]] = []
    for row in order[first : first + count]:
        fields = row.get("fields")
        wire_rows.append(
            {"key": row["key"], "fields": None if not fields else [{"key": k, "value": v} for k, v in fields.items()]}
        )
    return {
        "first": first,
        "total": total,
        "rows": wire_rows,
        "focus": focus or None,
        "focus_at": at.get(focus) if focus else None,
        "selected": selected if selected and selected in at else None,
    }
