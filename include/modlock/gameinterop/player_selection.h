#pragma once

#include <cstddef>
#include <cstdint>

#include "modlock/export.h"
#include "modlock/gameinterop/hero_definitions.h"

namespace modlock::gameinterop {

// HeroChoice is the hero a player selects. A spectator selects none.
struct HeroChoice {
  // definition is the hero's native definition, borrowed for the call.
  void* definition = nullptr;
  // id is the hero ID the pawn holds once the game accepts the choice.
  uint32_t id = 0;
};

// PlayerSelectionCalls holds the server functions that give a connected player
// a hero pawn or an observer pawn. HeroDefinitions looks the hero up.
struct MODLOCK_API PlayerSelectionCalls {
  void* (*create_pawn)(void* controller, int team) = nullptr;
  void (*select_hero)(void* pawn, void* definition) = nullptr;
  // duplicate_heroes_allowed reports whether two players may have one hero now.
  // Without it a player who moves to the other team with a hero that another
  // player has can lose it.
  bool (*duplicate_heroes_allowed)() = nullptr;
  // change_pawn_team moves a hero pawn alone. The controller's own change
  // moves only the player's active pawn, which can be another one. Selection
  // works without it and leaves such a pawn on its team.
  void (*change_pawn_team)(void* pawn, int team) = nullptr;
  void* (*spawn_observer)(void* controller) = nullptr;
  void (*set_pawn)(void* controller, void* pawn, bool retain_old_pawn_team,
                   bool copy_movement_state, bool allow_team_mismatch,
                   bool preserve_movement_state) = nullptr;
  // remove deletes a hero pawn a move to the spectators stripped, through
  // UTIL_Remove. Selection works without it and leaves the stripped pawn.
  void (*remove)(void* entity) = nullptr;
  static std::expected<PlayerSelectionCalls, std::string> Resolve(const ModuleImage& server);
};

// ResetHeroPawn rebuilds the current hero with fresh native equipment and progression.
using ResetHeroPawn = int64_t (*)(void* pawn, bool reset_abilities);
MODLOCK_API std::expected<ResetHeroPawn, std::string> ResolveResetHeroPawn(
    const ModuleImage& server);

using RespawnPawn = void (*)(void* pawn, bool force);
MODLOCK_API std::expected<RespawnPawn, std::string> ResolveRespawnPawn(const ModuleImage& server);

// ChangeTeamKeepingHero moves a controller to another team with its hero pawn,
// which keeps its hero, abilities, items, health and place. The pawn's native
// team change also runs when its controller already reports the requested team.
struct MODLOCK_API ChangeTeamKeepingHero {
  // controller changes the controller and its pawn through the keep-hero wrapper.
  void (*controller)(void*, int) = nullptr;
  // pawn changes the pawn through the base pawn's native team operations.
  void (*pawn)(void*, int) = nullptr;
  // keep_hero is the controller flag the game's wrapper clears during a move.
  size_t keep_hero = 0;

  explicit operator bool() const { return controller && pawn; }

  // Move runs both native transitions with hero teardown disabled. Calls are
  // synchronous and run on the engine thread, with no C++ exceptions.
  void Move(void* controller_entity, void* pawn_entity, int team) const;

  // MovePawn runs the pawn's transition alone, for a controller already on team.
  void MovePawn(void* controller_entity, void* pawn_entity, int team) const;
};

MODLOCK_API std::expected<ChangeTeamKeepingHero, std::string> ResolveChangeTeamKeepingHero(
    const ModuleImage& server);

}  // namespace modlock::gameinterop
