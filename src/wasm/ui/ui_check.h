#pragma once

#include <cstddef>
#include <cstdint>
#include <string_view>

#include "src/wasm/ui/ui.pb.h"
#include "try.h"

// The limits a renderer can draw, which the host holds every node to.
namespace modlock::wasm {

// kMaxSlot is the highest player slot.
inline constexpr int32_t kMaxSlot = 63;

// kMaxNodes bounds one tree, which keeps every redraw cheap.
inline constexpr size_t kMaxNodes = 512;

// kMaxId bounds a node's id and a list row's key, in bytes.
inline constexpr size_t kMaxId = 64;

// IsName reports whether text can name a press, a handle or a panel: one to
// 64 letters, digits, '_', '-' and '.'.
bool IsName(std::string_view text);

// CheckNode returns why node cannot be drawn, if it cannot.
[[nodiscard]] Result<> CheckNode(const ui::Node& node);

}  // namespace modlock::wasm
