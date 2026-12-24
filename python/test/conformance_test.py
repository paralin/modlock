"""conformance_test holds the interface module to the schema's encoding."""

import dataclasses
import unittest
from collections.abc import Callable

import bridge
import conformance_cases
import modlock
from modlock import Player, ui, wire


def _raw(message: str, name: str, data: bytes) -> list[bytes]:
    """_raw returns the bytes of field name of an encoded message, one for each
    value it holds."""
    [field] = [each for each in modlock._SCHEMA[message][1] if each.name == name]
    alone = dataclasses.replace(field, kind="bytes", message=None, optional=False, repeated=True)
    return wire.decode({message: (None, [alone])}, message, data)[name]


class ConformanceTest(unittest.TestCase):
    """ConformanceTest draws each case for one player from an empty screen. It
    compares messages rather than their bytes, since the codecs order a message's
    fields each in their own way."""

    def conforms(self, message: str, got: bytes, want: str) -> None:
        """conforms checks an encoded message against the hex digits of the
        schema's."""
        self.assertEqual(len(got), len(want) // 2)
        decoded = wire.decode(modlock._SCHEMA, message, got)
        self.assertEqual(decoded, wire.decode(modlock._SCHEMA, message, bytes.fromhex(want)))

    def drawn(self, index: int, draw: Callable[[Player], object]) -> bytes:
        """drawn returns the encoded node at index of the ones draw sends."""
        player = Player(3)
        ui.hide(player)
        bridge.calls.clear()
        draw(player)
        [call] = bridge.calls
        [request] = _raw("Call", "request", call)
        [change] = _raw("UiRequest", "change", request)
        return _raw("Change", "set", change)[index]

    def test_elements(self) -> None:
        """Every element and property sends what the schema gives. The root comes
        after the element."""
        for name, draw, want in conformance_cases.ELEMENTS:
            with self.subTest(name):
                node = self.drawn(-2, lambda player, draw=draw: ui.show(player, draw()))
                self.conforms("Node", node, want)

    def test_steps(self) -> None:
        """Every timeline step sends what the schema gives."""
        steps = [step for _, step, _ in conformance_cases.STEPS]
        root = self.drawn(-1, lambda player: ui.play_timeline(player, "a", steps))
        [timeline] = _raw("Node", "timelines", root)
        for (name, _, want), step in zip(conformance_cases.STEPS, _raw("Timeline", "steps", timeline), strict=True):
            with self.subTest(name):
                self.conforms("TimelineStep", step, want)

    def test_hud(self) -> None:
        """Hiding every part of the HUD sends what the schema gives."""
        root = self.drawn(-1, lambda player: ui.hide_hud(player, conformance_cases.PARTS))
        self.conforms("Node", root, conformance_cases.HUD)


if __name__ == "__main__":
    unittest.main()
