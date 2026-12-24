#pragma once

#include <cstddef>
#include <expected>
#include <string>
#include <string_view>

#include "src/wasm/ui/ui.pb.h"

namespace modlock::wasm {

// kMaxNodes bounds one tree, which keeps every redraw cheap.
inline constexpr size_t kMaxNodes = 512;

// kMaxId bounds a node's id and a list row's key, in bytes.
inline constexpr size_t kMaxId = 64;

// CheckNode returns why node cannot be drawn, if it cannot: each field must
// fit the limits a renderer draws within, and an image, a layout or a style
// sheet must come from the game's content or the mod's own addon.
std::expected<void, std::string> CheckNode(const ui::Node& node);

}  // namespace modlock::wasm
