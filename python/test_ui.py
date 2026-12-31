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


def seat(slot: int, name: str, generation: int, away: bool = False) -> modlock.Connection:
    """seat returns the connection of the player name in slot."""
    player = modlock.Player(slot)
    return modlock.Connection.of(player=player, name=name, generation=generation, away=away)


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


class HudOverridesTest(unittest.TestCase):
    """HudOverridesTest checks minimap markers, top-bar overrides, unsecured
    souls and item overrides on the root node."""

    def test_overrides_set_and_clear(self) -> None:
        """Each HUD override encodes onto the root node and clears when reset."""
        # Seat two players so top_bar_display fills names and heroes.
        connect(seat(0, "Ada", 1), seat(3, "Bebop", 2))
        viewer, other = modlock.Player(0), modlock.Player(3)

        # Apply each override on viewer's screen.
        self.assertTrue(
            ui.minimap_markers(
                viewer,
                [
                    {
                        "id": "beacon",
                        "x": 512,
                        "y": -256,
                        "image": "file://{images}/{addon}/beacon.png",
                        "color": "#ffaa00",
                        "size": 28,
                        "z_index": 5,
                    }
                ],
                {"min_x": -10752, "min_y": -10752, "max_x": 10752, "max_y": 10752},
            )
        )
        self.assertTrue(
            ui.top_bar_display(
                viewer,
                [
                    {
                        "player": other,
                        "portrait": "file://{images}/{addon}/admin.png",
                        "badge": {"color": "#ffd24a", "text": "VIP", "size": 18},
                    }
                ],
            )
        )
        self.assertTrue(ui.unsecured_souls(viewer, 1250))
        self.assertTrue(
            ui.item_display(
                viewer,
                [
                    {
                        "item": "upgrade_ability_power_shard",
                        "css_class": "powerShard",
                        "image": "file://{images}/{addon}/relic.png",
                        "name": "Relic",
                        "description": "Triggers a custom effect.",
                    }
                ],
            )
        )

        # Verify every field encoded cleanly onto the root node.
        node = root()
        self.assertEqual(len(node["minimap_markers"]), 1)
        self.assertEqual(node["minimap_markers"][0]["id"], "beacon")
        self.assertEqual(node["minimap_markers"][0]["color"], 0xFFAA00FF)
        self.assertEqual(node["minimap_bounds"]["max_x"], 10752)
        self.assertEqual(node["top_bar_display"][0]["player"], other)
        self.assertEqual(node["top_bar_display"][0]["hero"], "hero_bebop")
        self.assertEqual(node["top_bar_display"][0]["badge"]["text"], "VIP")
        self.assertEqual(node["unsecured_souls"], 1250)
        self.assertEqual(node["item_display"][0]["css_class"], "powerShard")

        # Clearing every override removes it from the root node.
        self.assertTrue(ui.minimap_markers(viewer))
        self.assertTrue(ui.top_bar_display(viewer))
        self.assertTrue(ui.unsecured_souls(viewer, None))
        self.assertTrue(ui.item_display(viewer))
        cleared = root()
        self.assertEqual(cleared["minimap_markers"], [])
        self.assertEqual(
            cleared.get("minimap_bounds"),
            {"min_x": 0.0, "min_y": 0.0, "max_x": 0.0, "max_y": 0.0},
        )
        self.assertEqual(cleared["top_bar_display"], [])
        self.assertIsNone(cleared.get("unsecured_souls"))
        self.assertEqual(cleared["item_display"], [])


class LeaveTest(unittest.TestCase):
    """LeaveTest checks what the library keeps of a player who leaves."""

    def setUp(self) -> None:
        """Slots 4 and 5 each have a player, whose screens hide a part of the
        HUD, free the cursor and hold a route and a notice."""
        connect(seat(4, "Ada", 1), seat(5, "Bebop", 2))
        for slot in (4, 5):
            player = modlock.Player(slot)
            ui.hide_hud(player, ["souls"])
            ui.free_cursor(player, True)
            ui.route(player, "stock", [slot])
            ui.toast(player, "Welcome")

    def tearDown(self) -> None:
        """Everyone leaves, so no test starts with another's players."""
        connect()

    def assert_fresh(self, slot: int) -> None:
        """assert_fresh checks that slot's next screen goes whole and holds
        only what the mod now shows."""
        ui.show(modlock.Player(slot), ui.label()["Hello"])
        change = sent[-1]["change"]
        self.assertTrue(change["reset"])
        self.assertEqual([node["text"] for node in change["set"]], ["Hello", ""])
        self.assertEqual((root()["hide_hud"], root()["free_cursor"]), ([], False))

    def test_a_slot_starts_over_after_a_leave(self) -> None:
        """A player who takes a slot some time after its last one left starts
        with nothing of theirs, and the player who stayed keeps their screen."""
        connect(seat(5, "Bebop", 2))
        connect(seat(4, "Cora", 3), seat(5, "Bebop", 2))
        self.assert_fresh(4)
        ui.hide_hud(modlock.Player(5), ["souls", "minimap"])
        self.assertFalse(sent[-1]["change"]["reset"])
        self.assertTrue(root()["free_cursor"])

    def test_a_slot_starts_over_when_taken_at_once(self) -> None:
        """A player who has the slot in the next player list starts over too."""
        connect(seat(4, "Cora", 3), seat(5, "Bebop", 2))
        self.assert_fresh(4)

    def test_a_returning_player_keeps_their_screen(self) -> None:
        """A player who was only away gets their whole screen back."""
        connect(seat(4, "Ada", 1, away=True), seat(5, "Bebop", 2))
        back = seat(4, "Ada", 1)
        connect(back, seat(5, "Bebop", 2))
        deliver("PlayerReturned", "PlayerReturnedEvent", {"connection": back})
        self.assertEqual(sent[-1]["player"], modlock.Player(4))
        self.assertTrue(sent[-1]["change"]["reset"])
        self.assertEqual(len(root()["hide_hud"]), 1)
        self.assertTrue(root()["free_cursor"])


if __name__ == "__main__":
    unittest.main()
