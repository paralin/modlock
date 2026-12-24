#pragma once

#include <cstdint>
#include <optional>
#include <tuple>
#include <vector>

#include "src/wasm/players/players.pb.h"
#include "wasm/players/attendance.h"
#include "wasm/runtime/mods.h"

namespace modlock::wasm {

// PlayerFeed keeps a running mod's list of its players current: the mod hears
// PlayersChanged before its next event after the players, their roles or
// their languages changed, and each join, leave, absence and return once.
class PlayerFeed {
 public:
  // mod and game outlive the feed.
  PlayerFeed(LoadedMod& mod, Game& game) : mod_(mod), game_(game) {}

  // Report delivers the leaves Leave deferred, and then the player list when
  // it changed since the instance last heard it.
  void Report();

  // Leave tells the mod that the player in slot left, if it heard them join.
  // reason is the engine's disconnect reason, and nullopt when they stay but
  // the mod stops serving them. A leave during one of the mod's events,
  // which nothing may interrupt, waits for the next report.
  void Leave(int32_t slot, std::optional<int32_t> reason, bool during_event);

  // Rescope makes the next report send the list again, for a new scope.
  void Rescope() { reported_.reset(); }

  // Reset forgets what the last instance heard.
  void Reset();

 private:
  LoadedMod& mod_;
  Game& game_;
  // reported_ is the connection, roles and language revisions the running
  // instance last heard, or nullopt before it heard them.
  std::optional<std::tuple<uint64_t, uint64_t, uint64_t>> reported_;
  // attendance_ is the players the running instance heard join.
  Attendance attendance_;
  std::vector<players::PlayerLeftEvent> deferred_;
};

}  // namespace modlock::wasm
