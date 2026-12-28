"""test_seat checks that a player's seat follows the hero a mod selects. A
stand-in for the runtime's bridge plays the game, and events reach the library
encoded, as the host sends them. Run it with python3 -m unittest test_seat in
this directory."""

import sys
import types
import unittest
from collections.abc import Callable
from typing import Any

# _hero is the hero, team and health of the player in slot 0.
_hero = {"hero": 7, "team": 3, "health": 600}

# _asked records each hero and team the library asked for.
_asked: list[tuple[int, int]] = []

# _handlers holds the handler the library gave the bridge.
_handlers: list[Callable[[bytes], bytes]] = []


def _call(request: bytes) -> bytes:
    """_call answers one call as the host does. A selected hero never loads."""
    call = _decode("Call", request)
    response = b""
    if call["method"] == "Pawn":
        response = _encode("PawnResponse", {"pawn": {"entity": 100, **_hero}})
    elif call["method"] == "SelectHero":
        asked = _decode("SelectHeroRequest", call["request"])
        _asked.append((asked["hero"], asked["team"]))
        response = _encode("HeroResponse", {"hero": asked["hero"]})
    return _encode("Reply", {"response": response})


# The library loads its bridge as it is imported, so the stand-in goes first.
_bridge: Any = types.ModuleType("_modlock")
_bridge.call = _call
_bridge.log = print
_bridge.handle = _handlers.append
sys.modules["_modlock"] = _bridge

import modlock  # noqa: E402
from modlock import wire  # noqa: E402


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


def frame(seconds: float) -> list[tuple[int, int]]:
    """frame runs one frame and returns the heroes it asked for."""
    _asked.clear()
    deliver("Frame", "FrameEvent", {"time_seconds": seconds})
    return list(_asked)


class SeatTest(unittest.TestCase):
    """SeatTest checks seat and select_hero together."""

    def test_seat_follows_the_selected_hero(self) -> None:
        """The seat takes the selected hero and team where it names them, and
        waits a second before it asks for them again."""
        joined = modlock.Connection(
            player=modlock.Player(0), name="Ada", steam_id=9, bot=False, ready=True, generation=1, away=False
        )
        deliver("PlayersChanged", "PlayersChangedEvent", {"players": [joined]})
        player = modlock.Player(0)
        self.assertTrue(player.seat(hero=7, team=3))
        self.assertEqual(frame(10), [])
        self.assertEqual(player.select_hero(13, 2), 13)
        self.assertEqual(frame(10.5), [])
        self.assertEqual(frame(11.5), [(13, 2)])

        # A seat for any hero, on no team, stays open to both.
        self.assertTrue(player.seat())
        self.assertEqual(player.select_hero(13, 2), 13)
        self.assertEqual(frame(20), [])

        # A spectator stays one until the mod selects a hero for them.
        self.assertTrue(player.seat(hero=7, team=3))
        self.assertTrue(player.spectate())
        self.assertEqual(frame(30), [])
        self.assertEqual(frame(50), [])
        self.assertEqual(player.select_hero(13, 2), 13)
        self.assertEqual(frame(52), [(13, 2)])


if __name__ == "__main__":
    unittest.main()
