#include "host_app/game_dump/world_dump.h"

#include <iostream>
#include <string_view>

#include "modlock/gameinterop/engine_server.h"

namespace modlock::host_app {

std::expected<void, std::string> WorldDump::Watch(EngineHost& engine) {
  auto world = engine.OnWorld({}, [this, &engine](std::string_view) { Write(engine); });
  if (!world) {
    return std::unexpected(world.error());
  }
  world_ = std::move(*world);
  return {};
}

void WorldDump::Write(EngineHost& engine) {
  if (written_) {
    return;
  }
  written_ = WriteGameDump(engine.Paths(), std::filesystem::absolute(directory_));
  if (auto server = gameinterop::EngineServer::Resolve()) {
    static_cast<void>(server->ServerCommand("quit\n"));
  }
}

std::expected<void, std::string> WorldDump::Report() const {
  if (!written_) {
    return std::unexpected("dump: the world never became ready");
  }
  if (!*written_) {
    return std::unexpected("dump: " + written_->error());
  }
  const auto& counts = **written_;
  std::cout << "Dumped " << counts.classes << " schema classes, " << counts.enums << " enums, "
            << counts.designer_names << " designer names, " << counts.data_maps << " data maps, "
            << counts.inputs << " inputs, " << counts.outputs << " outputs, " << counts.variables
            << " console variables and " << counts.commands << " commands to "
            << directory_.string() << ".\n";
  return {};
}

}  // namespace modlock::host_app
