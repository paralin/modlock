"""test_fields checks what modlock reads and writes in an entity's fields. A
stand-in for the runtime's bridge keeps each write. Run it with
python3 -m unittest test_fields in this directory."""

import sys
import types
import unittest
from typing import Any

# _written holds the value of each write, or None for one without a value.
_written: list[Any] = []


def _call(request: bytes) -> bytes:
    """_call answers one call as the host does."""
    call = wire.decode(modlock._SCHEMA, "Call", request)  # pyright: ignore[reportPrivateUsage]
    if call["method"] == "WriteField":
        request = wire.decode(modlock._SCHEMA, "WriteFieldRequest", call["request"])  # pyright: ignore[reportPrivateUsage]
        _written.append(request["value"])
    return wire.encode(modlock._SCHEMA, "Reply", {"response": b""})  # pyright: ignore[reportPrivateUsage]


# The library loads its bridge as it is imported, so the stand-in goes first.
_bridge: Any = types.ModuleType("_modlock")
_bridge.call = _call
_bridge.log = print
_bridge.handle = lambda handler: None  # pyright: ignore[reportUnknownLambdaType]
sys.modules["_modlock"] = _bridge

import modlock  # noqa: E402
from modlock import wire  # noqa: E402


class FieldsTest(unittest.TestCase):
    """FieldsTest checks how a field's value passes between a mod and the host."""

    def test_a_write_carries_a_zero(self) -> None:
        """The host gets 0 and False as values, since it refuses a write that
        holds none."""
        for field_type, value in (("int32", 0), ("bool", False)):
            self.assertTrue(modlock.write_field(1, "CBaseEntity", "m_field", field_type, value))
            self.assertIs(type(_written[-1]), bool if field_type == "bool" else float)
            self.assertEqual(_written[-1], value)


if __name__ == "__main__":
    unittest.main()
