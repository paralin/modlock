"""bridge loads the library over a host that records each call, for the tests
to read back what a mod sent."""

import sys
import types
from pathlib import Path
from typing import Any

# calls holds each encoded Call the library sent, oldest first.
calls: list[bytes] = []

# replies holds the encoded Reply of each next call; a call past them succeeds.
replies: list[bytes] = []


def _call(request: bytes) -> bytes:
    """_call records request and answers it with the next reply."""
    calls.append(request)
    return replies.pop(0) if replies else b""


# Stand in for the runtime's bridge before the library loads.
sys.path.insert(0, str(Path(__file__).parent.parent))
_host = types.ModuleType("_modlock")
_host.__dict__.update(call=_call, log=print, handle=lambda handler: None)
sys.modules["_modlock"] = _host

import modlock  # noqa: E402
from modlock import wire  # noqa: E402

# REFUSED is the reply of a call the host refuses.
REFUSED = wire.encode(modlock._SCHEMA, "Reply", {"error": "gone"})


def changes() -> list[dict[str, Any]]:
    """changes returns the interface changes sent since the last call."""
    sent: list[dict[str, Any]] = []
    for call in calls:
        decoded = wire.decode(modlock._SCHEMA, "Call", call)
        if _get(decoded, "method") == "Ui":
            request = wire.decode(modlock._SCHEMA, "UiRequest", _get(decoded, "request"))
            sent.append(_get(request, "change"))
    calls.clear()
    return sent


def _get(message: Any, name: str) -> Any:
    """_get returns the field name of a decoded message."""
    return message[name] if isinstance(message, dict) else getattr(message, name)
