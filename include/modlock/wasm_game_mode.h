#pragma once

#include <optional>
#include <string_view>

#include "src/wasm/manifest.pb.h"

namespace modlock::wasm {

// ParseGameMode returns the mode that mod.json's gameMode spells as name, or
// nullopt for a name it does not take. It spells the names itself because the
// SDK library does not export the enum's descriptor on Windows.
[[nodiscard]] constexpr std::optional<Manifest::GameMode> ParseGameMode(std::string_view name) {
  if (name == "GAME_MODE_NORMAL") return Manifest::GAME_MODE_NORMAL;
  if (name == "GAME_MODE_STREET_BRAWL") return Manifest::GAME_MODE_STREET_BRAWL;
  return std::nullopt;
}

// GameModeConfig returns the console line that makes the server's match play
// in mode. Run it once a world is ready, before its match starts, for the game
// sets up a mode's lanes and structures as the match begins. Before the first
// world it crashes the game, so it cannot be an engine argument. The variable
// holds across map changes, so a server that changes games runs the line for
// the standard match too.
[[nodiscard]] constexpr std::string_view GameModeConfig(Manifest::GameMode mode) {
  return mode == Manifest::GAME_MODE_STREET_BRAWL ? "citadel_gamemode_streetbrawl_enabled 1\n"
                                                  : "citadel_gamemode_streetbrawl_enabled 0\n";
}

}  // namespace modlock::wasm
