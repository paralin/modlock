#pragma once

#include <string>
#include <string_view>
#include <vector>

#include "modlock/export.h"

namespace modlock::wasm {

// ConsoleCommand is one command of a console line: its name, without quotes,
// and the text after it. It borrows both from the line.
struct ConsoleCommand {
  std::string_view name;
  std::string_view arguments;
};

// SplitConsoleLine splits line into the commands the engine's command buffer
// could run from it. It breaks at every newline and semicolon, even inside
// quotes, and ends a name at the tokenizer's break characters, so it may find
// more commands than the engine runs but never fewer. Empty commands are
// dropped. A host that must know which variables a mod's line may set reads
// their names here, as the names toggle, incrementvar, multvar and cyclevar
// take first in their arguments. It may be called from any thread.
[[nodiscard]] MODLOCK_API std::vector<ConsoleCommand> SplitConsoleLine(std::string_view line);

// RefuseConsoleLine returns why a mod may not run line at the server console,
// or an empty string when it may. A mod changes the game: its rules, its map,
// its players and its recording. It may not reach the engine's controls for
// files, logging, network addresses, config execution or the process, define
// a command that runs later, set a refused variable through toggle and its
// kin, or create and drive entities past a mod's own checked calls.
//
// The sandbox's console service checks every line with this before the line
// reaches the engine. A host that sends a mod's text to the console by another
// path, such as a mode's server settings, must check each line the same way,
// so one rule decides what a mod may run. It reads no state and may be called
// from any thread.
[[nodiscard]] MODLOCK_API std::string RefuseConsoleLine(std::string_view line);

}  // namespace modlock::wasm
