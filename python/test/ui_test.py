"""ui_test checks the changes the interface module sends the host."""

import unittest
from typing import Any

import bridge
from modlock import Player, UiWindowEvent, hud, ui


class InterfaceTest(unittest.TestCase):
    """InterfaceTest draws for one player from an empty screen."""

    def setUp(self) -> None:
        """setUp hides what the last test showed."""
        self.player = Player(3)
        ui.hide(self.player)
        bridge.replies.clear()
        bridge.changes()

    def change(self) -> dict[str, Any]:
        """change returns the one change sent since the last."""
        [change] = bridge.changes()
        return change

    def nodes(self) -> dict[str, dict[str, Any]]:
        """nodes returns the one change's nodes by id."""
        return {node["id"]: node for node in self.change()["set"]}

    def test_retained(self) -> None:
        """A redraw sends only what changed, and a keyed child keeps its id."""
        # The first draw sends the whole screen under its root.
        self.assertTrue(ui.show(self.player, ui.panel()[[ui.label(key=key)[key] for key in "ab"]]))
        change = self.change()
        self.assertTrue(change["reset"])
        ids = {node["text"]: node["id"] for node in change["set"] if node["kind"] == "label"}
        self.assertEqual(change["set"][-1]["id"], "")

        # The same tree sends nothing.
        ui.show(self.player, ui.panel()[[ui.label(key=key)[key] for key in "ab"]])
        self.assertEqual(bridge.changes(), [])

        # Swapping keyed children changes only their parent.
        ui.show(self.player, ui.panel()[[ui.label(key=key)[key] for key in "ba"]])
        change = self.change()
        self.assertEqual([node["children"] for node in change["set"]], [[ids["b"], ids["a"]]])

        # Dropping one removes its node.
        ui.show(self.player, ui.panel()[[ui.label(key="b")["b"]]])
        self.assertEqual(self.change()["removed"], [ids["a"]])

    def test_refused(self) -> None:
        """A refused change goes again whole, and a refused screen is
        forgotten."""
        ui.show(self.player, "one")
        bridge.changes()
        bridge.replies.append(bridge.REFUSED)
        self.assertTrue(ui.show(self.player, "two"))
        self.assertEqual([change["reset"] for change in bridge.changes()], [False, True])

        # With both refused, the next draw starts whole.
        bridge.replies += [bridge.REFUSED] * 2
        self.assertFalse(ui.show(self.player, "three"))
        bridge.changes()
        ui.show(self.player, "three")
        self.assertTrue(self.change()["reset"])

    def test_style(self) -> None:
        """A style's lengths, colors, edges and transform take their wire
        forms."""
        ui.show(
            self.player,
            ui.panel(
                style={
                    "width": ui.pct(50),
                    "height": "fill",
                    "margin": (1, 2),
                    "color": "#ff0000",
                    "background": "red",
                    "text_align": "right",
                    "overflow": "clip",
                    "overflow_y": "scroll",
                    "scale": 2,
                    "gradient": {"colors": ("#000000", "#ffffff80")},
                    "transition": {"seconds": 1, "easing": "in_out"},
                }
            ),
        )
        style = self.nodes()["0"]["style"]
        self.assertEqual((style["width"]["percent"], style["height"]["fill"]), (50, 1))
        self.assertEqual([style["margin"][side] for side in ("top", "right", "bottom", "left")], [1, 2, 1, 2])
        self.assertEqual((style["color"], style["background"]), (0xFF0000FF, 0))
        self.assertEqual((style["text_align"], style["overflow_x"], style["overflow_y"]), ("end", "clip", "scroll"))
        self.assertEqual((style["transform"]["scale_x"], style["transform"]["scale_y"]), (2, 2))
        self.assertEqual([(stop["at"], stop["color"]) for stop in style["gradient"]["stops"]], [(0, 0xFF), (1, 0xFFFFFF80)])
        self.assertEqual(style["transition"]["easing"], "ease_in_out")

    def test_press(self) -> None:
        """A press runs its button's handler, and never a disabled one's."""
        pressed: list[str] = []
        ui.show(
            self.player,
            [
                ui.button(on_press=lambda player: pressed.append("live"))["Go"],
                ui.button(disabled=True, on_press=lambda player: pressed.append("disabled"))["No"],
            ],
        )
        for id, node in self.nodes().items():
            if node["kind"] == "button":
                ui._press(self.player, id)
        self.assertEqual(pressed, ["live"])

    def test_range(self) -> None:
        """A range reports a move apart from a hold, and its values on
        release."""
        heard: list[object] = []
        ui.show(
            self.player,
            ui.range_(
                handles=[{"name": "low", "value": 1}],
                on_change=lambda player, values: heard.append(values),
                on_hold=lambda player, handle, phase: heard.append((handle, phase)),
                on_move=lambda player, values: heard.append(("moved", values)),
            ),
        )
        for phase in ("pressed", "moved", "released"):
            ui._change(self.player, "0", ui.RangeEvent.of(handle="low", phase=phase, values=[2.0]))
        self.assertEqual(heard, [("low", "pressed"), ("moved", [2.0]), ("low", "released"), [2.0]])

    def test_list(self) -> None:
        """A list orders its rows, keeps the last of each key and sends the
        window the screen asks for."""
        rows = ui.Rows([{"key": f"r{i}", "rank": -i} for i in range(100)] + [{"key": "r99", "rank": 1}])
        self.assertEqual(len(rows), 100)
        ui.show(self.player, ui.list_(row_height=30, row=ui.label()["{name}"], rows=rows, selected="r99"))
        drawn = self.nodes()["0"]["list"]
        self.assertEqual((drawn["total"], len(drawn["rows"]), drawn["rows"][0]["key"]), (100, 50, "r98"))
        self.assertEqual((drawn["selected"], [node["id"] for node in drawn["row"]]), ("r99", [""]))

        # A window past the end moves back to end at the last row.
        ui._windowed(UiWindowEvent.of(player=self.player, node="0", first=95, count=10, focus="r99"))
        drawn = self.nodes()["0"]["list"]
        self.assertEqual((drawn["first"], drawn["rows"][-1]["key"], drawn["focus_at"]), (90, "r99", 99))

    def test_toast(self) -> None:
        """A toast shows until its time passes, and four at most stack."""
        ui._tick(10)
        for text in "abcde":
            ui.toast(self.player, text, seconds=1)
        bridge.changes()
        ui.hide_hud(self.player, ["minimap"])
        self.assertEqual(self.nodes()[""]["hide_hud"], ["minimap"])
        ui._tick(12)
        self.assertEqual(len(self.change()["removed"]), 5)

    def test_ability_display(self) -> None:
        """A row names its player and fills each slot, an empty one with
        zeros."""
        shown: ui.ShownAbility = {"name": "ability_hook", "image": "hook.png", "upgrades": 3}
        self.assertTrue(ui.ability_display(self.player, [{"player": self.player, "abilities": [shown, None]}]))
        [row] = self.nodes()[""]["ability_display"]
        self.assertEqual((row["player"], row["own"]), (self.player, True))
        self.assertEqual([slot["upgrades"] for slot in row["abilities"]], [3, 0])
        self.assertEqual(row["abilities"][0]["ability"], ui._item_id("ability_hook"))

    def test_route(self) -> None:
        """A route sends JSON, and refuses a name or a value it cannot
        carry."""
        self.assertTrue(ui.route(self.player, "shop.items", {"open": True}))
        self.assertEqual(self.nodes()["route:shop.items"]["data"], '{"open":true}')
        self.assertFalse(ui.route(self.player, "bad name", 1))
        self.assertFalse(ui.route(self.player, "shop", float("nan")))
        self.assertEqual(bridge.changes(), [])

    def test_kit(self) -> None:
        """The HUD kit marks the chosen tab and reports a press by index."""
        chosen: list[int] = []
        ui.show(
            self.player,
            hud.tabs(tabs=["One", "Two"], selected=0, on_select=lambda player, index: chosen.append(index)),
        )
        buttons = [id for id, node in self.nodes().items() if node["kind"] == "button"]
        for id in buttons:
            ui._press(self.player, id)
        self.assertEqual(sorted(chosen), [0, 1])


if __name__ == "__main__":
    unittest.main()
