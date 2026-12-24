#pragma once

#include "src/wasm/ui/ui.pb.h"
#include "try.h"

// The checks that hold every node to what a renderer can draw. The limits and the
// names' alphabets come from the rules the schema declares.
namespace modlock::wasm {

// CheckNode returns why node cannot be drawn, if it cannot.
[[nodiscard]] Result<> CheckNode(const ui::Node& node);

}  // namespace modlock::wasm
