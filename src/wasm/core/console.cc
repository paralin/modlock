#include "wasm/core/console.h"

#include <iostream>
#include <utility>

#include "modlock/gameinterop/console_variables.h"
#include "wasm/core/console_lines.h"

namespace modlock::wasm {

Result<> Console::Run(std::string line) {
  // Refuse a line that reaches outside the game.
  if (auto refused = RefuseConsoleLine(line); !refused.empty()) {
    return std::unexpected(std::move(refused));
  }

  // Hold the line until the world starts.
  if (!started_) {
    pending_.push_back(std::move(line));
    return {};
  }
  MODLOCK_TRY(server, services_.server());

  // A command that sets a variable may name a development-only or
  // cheat-protected one, which the console otherwise refuses. Exposing the
  // name of any other command finds no variable and changes nothing.
  if (auto variables = gameinterop::ConsoleVariables::Resolve()) {
    for (const auto& run : SplitConsoleLine(line)) {
      static_cast<void>(variables->AllowServerChanges(std::string(run.name).c_str()));
    }
  }
  if (!(*server)->ServerCommand((line + '\n').c_str())) {
    return std::unexpected("the server console is unavailable");
  }
  return {};
}

void Console::WorldStarting() {
  started_ = true;
  for (auto& line : std::exchange(pending_, {})) {
    if (auto run = Run(std::move(line)); !run) {
      std::cerr << "server command: " << run.error() << '\n';
    }
  }
}

void Console::WorldReady() {
  if (!started_) {
    WorldStarting();
  }
}

}  // namespace modlock::wasm
