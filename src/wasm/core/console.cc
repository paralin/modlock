#include "wasm/core/console.h"

#include <iostream>
#include <utility>

#include "modlock/gameinterop/console_variables.h"
#include "modlock/wasm_console_lines.h"

namespace modlock::wasm {

Console::Console(GameServices& services)
    : services_(services), queue_([this]() -> std::expected<ConsoleQueue::Run, std::string> {
        MODLOCK_TRY(server, services_.server());
        return [server = *server](const std::string& line) -> bool {
          if (auto variables = gameinterop::ConsoleVariables::Resolve()) {
            const auto cheats = variables->ReadBool("sv_cheats").value_or(false);
            for (const auto& run : SplitConsoleLine(line)) {
              const std::string name(run.name);
              static_cast<void>(variables->AllowServerChanges(name.c_str()));
              if (!cheats) {
                static_cast<void>(variables->AllowServerRun(name.c_str()));
              }
            }
          }
          return server->ServerCommand((line + '\n').c_str());
        };
      }) {}

void Console::WorldStarting() {
  for (const auto& error : queue_.Start()) {
    std::cerr << "server command: " << error << '\n';
  }
}

void Console::WorldReady() {
  if (!queue_.Started()) {
    WorldStarting();
  }
}

}  // namespace modlock::wasm
