#pragma once

#include <expected>
#include <filesystem>
#include <optional>
#include <string>
#include <utility>

#include "host_app/game_dump/game_dump.h"
#include "modlock/engine_host.h"

namespace modlock::host_app {

// WorldDump writes the game dump once the first world is ready, when every
// module has registered its schema, entity classes and console entries, then
// quits the server.
class WorldDump {
 public:
  // directory is where the dump goes.
  explicit WorldDump(std::filesystem::path directory) : directory_(std::move(directory)) {}

  WorldDump(const WorldDump&) = delete;
  WorldDump& operator=(const WorldDump&) = delete;

  // Watch waits for engine's first world. engine outlives the watch.
  std::expected<void, std::string> Watch(EngineHost& engine);

  // Stop ends the watch.
  void Stop() { world_.Reset(); }

  // Report prints what the dump holds, or returns why there is none.
  std::expected<void, std::string> Report() const;

 private:
  // Write writes the dump of engine's game, once.
  void Write(EngineHost& engine);

  std::filesystem::path directory_;
  // written_ is the dump's result once the world was ready.
  std::optional<std::expected<GameDumpCounts, std::string>> written_;
  Subscription world_;
};

}  // namespace modlock::host_app
