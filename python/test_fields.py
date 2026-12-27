"""test_fields checks what modlock reads and writes in an entity's fields. A
stand-in for the runtime's bridge answers every read with the same number and
keeps each write. Run it with python3 -m unittest test_fields in this
directory."""

import sys
import types
import unittest
from typing import Any

# _NO_ENTITY is what the host reads for a handle that names no entity.
_NO_ENTITY = 0xFFFFFFFF

# _held holds the number every field holds.
_held: list[int] = [0]

# _written holds the value of each write, or None for one without a value.
_written: list[Any] = []


def _call(request: bytes) -> bytes:
    """_call answers one call as the host does."""
    call = wire.decode(modlock._SCHEMA, "Call", request)  # pyright: ignore[reportPrivateUsage]
    if call["method"] == "WriteField":
        request = wire.decode(modlock._SCHEMA, "WriteFieldRequest", call["request"])  # pyright: ignore[reportPrivateUsage]
        _written.append(request["value"])
    name, value = ("FieldResponse", {"value": _held[0]})
    if call["method"] == "ReadFieldList":
        name, value = ("FieldListResponse", {"values": [_held[0]]})
    if call["method"] == "ReadFields":
        request = wire.decode(modlock._SCHEMA, "ReadFieldsRequest", call["request"])  # pyright: ignore[reportPrivateUsage]
        live, column = request["entities"][1:], modlock.FieldColumn(numbers=[1.0, 0.5], refused=[9], error="not a prop")
        read = modlock.FieldColumns(entities=live, gone=request["entities"][:1], columns=[column])
        name, value = ("ReadFieldsResponse", {"read": read})
    response = wire.encode(modlock._SCHEMA, name, value)  # pyright: ignore[reportPrivateUsage]
    return wire.encode(modlock._SCHEMA, "Reply", {"response": response})  # pyright: ignore[reportPrivateUsage]


# The library loads its bridge as it is imported, so the stand-in goes first.
_bridge: Any = types.ModuleType("_modlock")
_bridge.call = _call
_bridge.log = print
_bridge.handle = lambda handler: None  # pyright: ignore[reportUnknownLambdaType]
sys.modules["_modlock"] = _bridge

import modlock  # noqa: E402
from modlock import entities, wire  # noqa: E402

_VICTIM = (1, "CCitadel_Ability_Hook", "m_hHookVictim")


class FieldsTest(unittest.TestCase):
    """FieldsTest checks how a field's value passes between a mod and the host."""

    def test_a_handle_that_names_no_entity_reads_as_none(self) -> None:
        """Only the handle of no entity reads as None, and 0 stays 0."""
        _held[0] = _NO_ENTITY
        self.assertIsNone(modlock.read_field(*_VICTIM, "handle"))
        self.assertIsNone(modlock.read_modifier_field(1, "modifier", "CBaseModifier", "m_hCaster", "handle"))
        self.assertIsNone(entities.CCitadel_Ability_Hook(1).m_hHookVictim)
        for handle in (0, 42):
            _held[0] = handle
            self.assertEqual(modlock.read_field(*_VICTIM, "handle"), handle)
            target = entities.CCitadel_Ability_Hook(1).m_hHookVictim
            self.assertIsNotNone(target)
            self.assertEqual(target.handle if target else None, handle)

    def test_a_write_carries_a_zero(self) -> None:
        """The host gets 0 and False as values, since it refuses a write that
        holds none."""
        for field_type, value in (("int32", 0), ("bool", False)):
            self.assertTrue(modlock.write_field(1, "CBaseEntity", "m_field", field_type, value))
            self.assertIs(type(_written[-1]), bool if field_type == "bool" else float)
            self.assertEqual(_written[-1], value)

    def test_read_fields_answers_columns(self) -> None:
        """The live entities, the gone ones and the refused ones come back."""
        scale = modlock.FieldName(class_name="CGameSceneNode", field="m_flScale", type="float32")
        read = modlock.read_fields([7, 8, 9], [scale])
        assert read is not None
        self.assertEqual((read.entities, read.gone), ([8, 9], [7]))
        self.assertEqual(read.columns[0].numbers, [1.0, 0.5])
        self.assertEqual((read.columns[0].refused, read.columns[0].error), ([9], "not a prop"))

    def test_a_text_that_is_not_utf8_keeps_the_answer(self) -> None:
        """A byte that is no character reads as the replacement character."""
        column = wire.decode(modlock._SCHEMA, "FieldColumn", b"\x1a\x02a\xc3\x1a\x01b")  # pyright: ignore[reportPrivateUsage]
        self.assertEqual(column.texts, ["a\ufffd", "b"])

    def test_the_same_number_elsewhere_is_only_a_number(self) -> None:
        """A field of another type and a list keep the number."""
        _held[0] = _NO_ENTITY
        self.assertEqual(modlock.read_field(1, "CBaseEntity", "m_spawnflags", "uint32"), _NO_ENTITY)
        self.assertEqual(modlock.read_field_list(*_VICTIM, "handle"), [_NO_ENTITY])


if __name__ == "__main__":
    unittest.main()
