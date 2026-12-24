#pragma once

#include <iostream>
#include <optional>
#include <string_view>
#include <utility>

#include "modlock/gameinterop/game_rules.h"
#include "src/wasm/manifest.pb.h"

namespace modlock::wasm {

// ParseGameMode returns the mode that mod.json's gameMode spells as name, or
// nullopt for a name it does not take. It spells the names itself because the
// SDK library does not export the enum's descriptor on Windows.
[[nodiscard]] constexpr std::optional<Manifest::GameMode> ParseGameMode(std::string_view name) {
  if (name == "GAME_MODE_NORMAL") {
    return Manifest::GAME_MODE_NORMAL;
  }
  if (name == "GAME_MODE_STREET_BRAWL") {
    return Manifest::GAME_MODE_STREET_BRAWL;
  }
  return std::nullopt;
}

// WorldGameMode sets the game mode of each world a host loads. The game installs
// a world's rules, which hold the mode, only after the world is ready, and its
// match starts some frames later, so the mode is set on the world's first frame.
// Calls run on the engine thread.
class WorldGameMode {
 public:
  // WorldReady names the mode of the world that just became ready. A new world
  // plays the standard match, which needs no change.
  void WorldReady(Manifest::GameMode mode) { pending_ = mode == Manifest::GAME_MODE_STREET_BRAWL; }

  // Frame sets the mode of a world on its first frame and logs a refusal, which
  // leaves the standard match running.
  void Frame() {
    if (!std::exchange(pending_, false)) {
      return;
    }
    if (auto set = gameinterop::SetGameMode(gameinterop::NativeGameMode::kStreetBrawl); !set) {
      std::cerr << "[modlock] the game mode was not set: " << set.error() << '\n';
    }
  }

 private:
  bool pending_ = false;
};

}  // namespace modlock::wasm
