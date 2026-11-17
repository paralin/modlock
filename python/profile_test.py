# Tests of the Python library's handler timing, run against the generated
# module with a stand-in for the runtime's _modlock:
#
#   python3 -I python/profile_test.py

import contextlib
import gc
import json
import pathlib
import sys
import time
import types
import unittest
import weakref
from unittest import mock

# The stand-in runtime answers every host call with an empty reply and keeps
# the library's event function.
_runtime = types.ModuleType("_modlock")
_runtime.call = lambda request: b""
_runtime.log = lambda line: None
_runtime.handle = lambda handler: setattr(_runtime, "handler", handler)
sys.modules["_modlock"] = _runtime
sys.path.insert(0, str(pathlib.Path(__file__).parent))

import modlock  # noqa: E402
from modlock import wire  # noqa: E402

# The mod's handlers, each defined on its own line of this file.
counts = {"frames": 0, "ticks": 0, "commands": 0}
spend = {"ms": 0.0}
fake = {"now": 0.0}


@modlock.on_frame
def count_frame(event: modlock.FrameEvent) -> None:
    counts["frames"] += 1


modlock.every(0.01, lambda: counts.__setitem__("ticks", counts["ticks"] + 1))


@modlock.command("go")
def go(player: modlock.Player, args: str) -> None:
    counts["commands"] += 1


@modlock.on_world
def slow_world(name: str) -> None:
    fake["now"] += spend["ms"] / 1000


def deliver(method: str, kind: str, request: object) -> dict:
    """deliver sends the mod one host event and returns its decoded reply."""
    schema = modlock._SCHEMA
    call = wire.encode(schema, "Call", {"method": method, "request": wire.encode(schema, kind, request)})
    return wire.decode(schema, "Reply", _runtime.handler(call))


def frame(seconds: float) -> None:
    """frame delivers a frame at seconds on the game clock."""
    reply = deliver("Frame", "FrameEvent", modlock.FrameEvent(time_seconds=seconds))
    assert not reply["error"], reply["error"]


def profile(method: str) -> dict | None:
    """profile calls the profiler's service with method and decodes its answer."""
    reply = deliver("Serve", "ServiceCall", modlock.ServiceCall(service="modlock.profile", method=method))
    assert not reply["error"], reply["error"]
    payload = wire.decode(modlock._SCHEMA, "ServiceReply", reply["response"]).payload
    global last_payload
    last_payload = payload
    return json.loads(payload) if payload else None


# last_payload is the profiler's last answer as the library wrote it.
last_payload = b""


def line_of(code: str) -> int:
    """line_of returns the line of this file that starts with code."""
    lines = pathlib.Path(__file__).read_text().splitlines()
    return next(i for i, text in enumerate(lines, 1) if text.startswith(code))


def empty_sites() -> contextlib.AbstractContextManager[None]:
    """empty_sites starts the library's site table empty for one test."""
    stack = contextlib.ExitStack()
    stack.enter_context(mock.patch.object(modlock, "_sites", []))
    stack.enter_context(mock.patch.object(modlock, "_sites_by_code", {}))
    stack.enter_context(mock.patch.object(modlock, "_overflow_site", None))
    return stack


class ProfileTest(unittest.TestCase):
    def test_1_without_the_profiler_no_clock_is_read(self) -> None:
        with mock.patch.object(time, "perf_counter", side_effect=AssertionError("read the clock")) as clock:
            for i in range(1, 6):
                deliver("Command", "CommandEvent", modlock.CommandEvent(player=0, line="go"))
                frame(i)
        self.assertEqual(clock.call_count, 0)
        self.assertEqual(counts["frames"], 5)
        self.assertEqual(counts["commands"], 5)
        self.assertGreater(counts["ticks"], 0)

    def test_2_the_profiler_times_each_handler_by_its_function(self) -> None:
        # The first read turns timing on and reports nothing yet.
        self.assertEqual(profile("read")["sites"], [])
        # It starts with the library's mark, which the host looks for.
        self.assertTrue(last_payload.startswith(b'{"modlock": 1, "frames": '), last_payload)
        for i in range(10, 14):
            deliver("Command", "CommandEvent", modlock.CommandEvent(player=0, line="go"))
            frame(i)

        # The next read has each handler's calls, located at its function.
        read = profile("read")
        self.assertEqual(read["frames"]["calls"], 4)
        sites = {row["kind"]: row for row in read["sites"]}
        self.assertEqual(sites["on_frame"]["calls"], 4)
        self.assertEqual(sites["every"]["calls"], 4)
        self.assertEqual(sites["command /go"]["calls"], 4)
        self.assertTrue(sites["on_frame"]["at"].endswith(f"profile_test.py:{line_of('@modlock.on_frame')}"))
        self.assertTrue(sites["every"]["at"].endswith(f"profile_test.py:{line_of('modlock.every(')}"))
        self.assertTrue(sites["command /go"]["at"].endswith(f"profile_test.py:{line_of('@modlock.command')}"))

        # Stop turns timing off again.
        self.assertIsNone(profile("stop"))
        with mock.patch.object(time, "perf_counter") as clock:
            frame(14)
        self.assertEqual(clock.call_count, 0)

    def test_3_the_profiler_lists_each_event_over_4_ms(self) -> None:
        profile("read")
        with mock.patch.object(time, "perf_counter", side_effect=lambda: fake["now"]):
            # Twenty-two slow world events, the first 6 ms and the rest 5 ms.
            for i in range(22):
                spend["ms"] = 6.0 if i == 0 else 5.0
                deliver("World", "WorldEvent", modlock.WorldEvent(map="dl_midtown"))
            read = profile("read")

        # The first sixteen are listed with their busiest handler, and the
        # rest counted.
        self.assertEqual(len(read["slow"]), 16)
        self.assertEqual(read["slowMore"], 6)
        first = read["slow"][0]
        self.assertEqual((first["event"], first["kind"]), ("World", "on_world"))
        self.assertAlmostEqual(first["ms"], 6.0)
        self.assertAlmostEqual(first["siteMs"], 6.0)
        self.assertTrue(first["at"].endswith(f"profile_test.py:{line_of('@modlock.on_world')}"))
        self.assertEqual(profile("read")["slow"], [])
        profile("stop")

    def test_4_a_finished_handler_is_not_held(self) -> None:
        profile("read")
        with mock.patch.object(time, "perf_counter", side_effect=lambda: fake["now"]):
            # Each frame defines a callable class and runs one of it once.
            classes = []
            for i in range(20, 30):

                class Once:
                    def __call__(self) -> None:
                        pass

                classes.append(weakref.ref(Once))
                modlock.after(0, Once())
                del Once
                frame(i)
            frame(30)

            # Many handlers, each from its own code, hold a bounded table.
            for i in range(2 * modlock._SITES_KEPT):
                code = compile("lambda: None", f"generated{i}.py", "eval")
                modlock.after(0, eval(code))
            frame(31)
            read = profile("read")
        profile("stop")
        gc.collect()
        self.assertEqual([ref for ref in classes if ref() is not None], [])
        self.assertLessEqual(len(modlock._sites_by_code), modlock._SITES_KEPT + 1)
        calls = sum(row["calls"] for row in read["sites"] if row["kind"] in ("after", "other"))
        self.assertEqual(calls, 2 * modlock._SITES_KEPT + 10)

    def test_5_a_mods_own_profile_service_comes_first(self) -> None:
        @modlock.serve("modlock.profile")
        def own(method: str, payload: bytes) -> bytes:
            return b'"own ' + method.encode() + b'"'

        try:
            self.assertEqual(profile("read"), "own read")
            self.assertFalse(modlock._profiling)
        finally:
            del modlock._services["modlock.profile"]

    def test_6_a_command_while_not_profiling_names_no_site(self) -> None:
        # The command's run waits for the next frame without a kind to time it
        # by, since it times itself only while profiling.
        before = len(modlock._entries)
        deliver("Command", "CommandEvent", modlock.CommandEvent(player=0, line="go"))
        self.assertEqual([entry.kind for entry in modlock._entries[before:]], [None])
        frame(40)

    def test_7_a_chat_line_is_timed_once(self) -> None:
        # A chat line's handler is timed as on_chat, and the timer that runs it
        # adds no row.
        chats = []
        modlock.on_chat(chats.append)
        with empty_sites():
            try:
                profile("read")
                deliver("Chat", "ChatEvent", modlock.ChatEvent(player=modlock.Player(slot=0), text="hi"))
                frame(41)
                read = profile("read")
            finally:
                modlock._chats.remove(chats.append)
                profile("stop")
        self.assertEqual(len(chats), 1)
        kinds = [row["kind"] for row in read["sites"]]
        self.assertEqual(kinds.count("on_chat"), 1, read["sites"])
        self.assertNotIn("after", kinds, read["sites"])

    def test_8_the_site_table_is_bounded(self) -> None:
        # A long name keeps its first _NAME_BYTES bytes, in whole characters.
        self.enterContext(empty_sites())
        long = "é" * 200
        first = modlock._site_of("x" * 500, go)
        self.assertEqual(first.kind, "x" * modlock._NAME_BYTES)

        # Six hundred commands of distinct long names run while profiling, and
        # a thousand distinct sites, leave the table at its limit and one
        # overflow site, which every site past the limit shares.
        profile("read")
        try:
            for i in range(600):
                name = f"{i}{long}"
                modlock.command(name)(lambda player, args: None)
                deliver("Command", "CommandEvent", modlock.CommandEvent(player=0, line=name))
            frame(50)
            for i in range(1000):
                modlock._site_of(f"kind {i}", go)
            read = profile("read")
        finally:
            profile("stop")
        self.assertEqual(len(modlock._sites), modlock._SITES_KEPT + 1)
        self.assertLessEqual(len(read["sites"]), modlock._SITES_KEPT + 1)
        self.assertIs(modlock._site_of("new kind", go), modlock._site_of("another kind", frame))
        self.assertIs(modlock._site_of("x" * 500, go), first)
        self.assertTrue(all(len(row["kind"].encode()) <= modlock._NAME_BYTES for row in read["sites"]))


if __name__ == "__main__":
    unittest.main()
