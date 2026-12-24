#pragma once

#include <string>
#include <string_view>
#include <vector>

#include "modlock/wasm_console_lines.h"

namespace modlock::wasm {

// ConsoleCommand is one command of a console line: its name, without quotes,
// and the text after it.
struct ConsoleCommand {
  std::string_view name;
  std::string_view arguments;
};

// SplitConsoleLine splits line into the commands the engine's command buffer
// could run from it. It breaks at every newline and semicolon, even inside
// quotes, and ends a name at the tokenizer's break characters, so it may find
// more commands than the engine runs but never fewer. Empty commands are
// dropped. RefuseConsoleLine, the check built on it, is public in
// modlock/wasm_console_lines.h.
std::vector<ConsoleCommand> SplitConsoleLine(std::string_view line);

}  // namespace modlock::wasm
