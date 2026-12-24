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


# _Window is the rows of a list one player's screen shows: the place of the
# first, how many, and the key of the row with the focus.
type _Window = tuple[int, int, str]


# _DEFAULT_WINDOW is what a list shows before the screen asks for a window.
_DEFAULT_WINDOW: _Window = (0, 50, "")


# _MAX_WINDOW is the most rows a window holds.
_MAX_WINDOW = 256


def _fill_list(rows: Rows, window: _Window, selected: str | None) -> dict[str, Any]:
    """_fill_list returns the window of a list's rows as the list node's
    fields: the window moved back to end at the last row, the list's total,
    the focused key with its place while the list holds it, and the selected
    key only while the list holds it."""
    first, count, focus = window
    total = len(rows)
    count = min(count, _MAX_WINDOW, total)
    first = min(first, total - count)
    shown = rows._order[first : first + count]
    return {
        "first": first,
        "total": total,
        "rows": [{"key": row["key"], "fields": _entries(row.get("fields") or {})} for row in shown],
        "focus": focus or None,
        "focus_at": rows._at.get(focus) if focus else None,
        "selected": selected if selected and selected in rows._at else None,
    }
