"""test_ui checks what modlock.ui sends the host. A stand-in for the runtime's
bridge answers the library's calls, and events reach the library encoded, as
the host sends them. Run it with python3 -m unittest test_ui in this
directory."""

import sys
import types
import unittest
from collections.abc import Callable
from typing import Any

# _HEROES holds the hero of each slot that has one: slot 0's is Atlas and
# slot 3's is Bebop.
_HEROES = {0: 6, 3: 15}

# sent records each change the library sent, with its player.
sent: list[dict[str, Any]] = []

# _handlers holds the handler the library gave the bridge.
_handlers: list[Callable[[bytes], bytes]] = []


def _call(request: bytes) -> bytes:
    """_call answers one call as the host does."""
    call = _decode("Call", request)
    if call["method"] == "Ui":
        sent.append(_decode("UiRequest", call["request"]))
    response = b""
    if call["method"] == "Pawn":
        slot = _decode("PlayerRequest", call["request"])["player"].slot
        if slot in _HEROES:
            response = _encode("PawnResponse", {"pawn": {"entity": 100 + slot, "hero": _HEROES[slot]}})
    return _encode("Reply", {"response": response})


# The library loads its bridge as it is imported, so the stand-in goes first.
_bridge: Any = types.ModuleType("_modlock")
_bridge.call = _call
_bridge.log = print
_bridge.handle = _handlers.append
sys.modules["_modlock"] = _bridge

import modlock  # noqa: E402
from modlock import ui, wire  # noqa: E402


def _decode(name: str, data: bytes) -> Any:
    """_decode returns the message name in data."""
    return wire.decode(modlock._SCHEMA, name, data)  # pyright: ignore[reportPrivateUsage]


def _encode(name: str, value: Any) -> bytes:
    """_encode returns the message name holding value."""
    return wire.encode(modlock._SCHEMA, name, value)  # pyright: ignore[reportPrivateUsage]


def deliver(method: str, event: str, value: Any) -> None:
    """deliver sends the library an event and raises the error it answers."""
    call = _encode("Call", {"method": method, "request": _encode(event, value)})
    reply = _decode("Reply", _handlers[0](call))
    if reply["error"]:
        raise AssertionError(reply["error"])


def connect(*connections: modlock.Connection) -> None:
    """connect reports connections as the server's whole player list."""
    deliver("PlayersChanged", "PlayersChangedEvent", {"players": connections})


def seat(slot: int, name: str, generation: int) -> modlock.Connection:
    """seat returns the connection of the player name in slot."""
    player = modlock.Player(slot)
    return modlock.Connection.of(player=player, name=name, generation=generation)


def root() -> dict[str, Any]:
    """root returns the root node of the last change sent."""
    return next(node for node in sent[-1]["change"]["set"] if node["id"] == "")


class AbilityDisplayTest(unittest.TestCase):
    """AbilityDisplayTest checks the rows ability_display sends."""

    def test_rows_name_their_players(self) -> None:
        """Each row carries its player's slot, name and hero, with its
        abilities' pictures and upgrades; the viewer's row is its own."""
        connect(seat(0, "Ada", 1), seat(3, "Bebop", 2))
        viewer, other = modlock.Player(0), modlock.Player(3)
        hook: ui.ShownAbility = {"name": "", "image": "hook.psd", "upgrades": 3}
        rows: list[ui.AbilityRow] = [
            {"player": viewer, "abilities": [hook, None]},
            {"player": other, "abilities": [hook]},
        ]
        self.assertTrue(ui.ability_display(viewer, rows))
        shown = root()["ability_display"]
        self.assertEqual(
            [(row["player"], row["name"], row["hero"], row["own"]) for row in shown],
            [(viewer, "Ada", "hero_atlas", True), (other, "Bebop", "hero_bebop", False)],
        )
        self.assertEqual(
            [[(each["image"], each["upgrades"]) for each in row["abilities"]] for row in shown],
            [[("hook.psd", 3), ("", 0)], [("hook.psd", 3)]],
        )

        # Without rows the root shows none, and the game's own come back.
        self.assertTrue(ui.ability_display(viewer))
        self.assertEqual(root()["ability_display"], [])


if __name__ == "__main__":
    unittest.main()
