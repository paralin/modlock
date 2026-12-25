#include <cstdio>

#include "gameinterop/entities/entity_list.h"
#include "gameinterop/live_memory.h"
#include "gameinterop/pawn/pawn_observer_internal.h"
#include "modlock/gameinterop/native_damage.h"
#include "modlock/gameinterop/pawn_observer.h"
#include "modlock/gameinterop/player_teams.h"

namespace modlock::gameinterop {

std::expected<std::pair<unsigned char*, unsigned char*>, std::string>
PawnObserver::ControllerOfSlot(int32_t slot) {
  // Check the slot and the layout.
  if (!IsPlayerSlot(slot) || !seams_.entity_system) {
    return std::unexpected("player controller unavailable");
  }
  if (auto resolved = ResolveHeroLayout(); !resolved) {
    return std::unexpected(resolved.error());
  }

  // Find the controller at index slot + 1.
  auto system = seams_.entity_system();
  if (!system) {
    return std::unexpected(system.error());
  }
  auto* list = EntityListOf(*system);
  auto* controller = static_cast<unsigned char*>(EntityOfIndex(list, slot + 1));
  if (!controller) {
    return std::unexpected("player controller unavailable");
  }
  return std::pair{controller, list};
}

std::optional<uint8_t> PawnObserver::ControllerTeam(int32_t slot) {
  const auto current = ControllerOfSlot(slot);
  if (!current) {
    return std::nullopt;
  }
  return current->first[layout_.team];
}

std::expected<void, std::string> PawnObserver::RespawnPlayer(
    int32_t slot, uint32_t generation, RespawnPawn respawn,
    const ChangeTeamKeepingHero& change_team) {
  // Check the request and the connection.
  if (!IsPlayerSlot(slot) || !respawn || !seams_.slot_state || !seams_.entity_system) {
    return std::unexpected("native player respawn unavailable");
  }
  const auto connection = seams_.slot_state(slot);
  if (!connection.occupied || connection.generation != generation) {
    return std::unexpected("player connection changed before respawn");
  }
  const auto current = ControllerOfSlot(slot);
  if (!current) {
    return std::unexpected(current.error());
  }

  // Find the player's hero pawn.
  const auto [controller, list] = *current;
  const auto handle = ReadAt<uint32_t>(controller, *layout_.hero_pawn_handle);
  void* pawn = EntityOfHandle(list, handle);
  if (!pawn) {
    return std::unexpected("player hero pawn unavailable");
  }

  // A pawn without a hero is the game's placeholder for a player who has not
  // been given one; respawning it only prints "unknown respawned" and leaves
  // it without a hero.
  if (ReadAt<uint32_t>(pawn, layout_.hero_id) == 0) {
    const bool loading =
        layout_.loading_hero_id && ReadAt<uint32_t>(pawn, *layout_.loading_hero_id) != 0;
    return std::unexpected(loading ? "player's hero is still loading"
                                   : "player has no hero to respawn; select one first");
  }

  // Respawn a dead hero on its player's team. A controller's team change
  // reaches only the active pawn, so the hero can still be on another one.
  if (ReadAt<int32_t>(pawn, layout_.health) <= 0) {
    const uint8_t team = controller[layout_.team];
    if (!IsPlayingTeam(team)) {
      return std::unexpected("player is on no team to respawn on");
    }
    if (ReadAt<uint8_t>(pawn, layout_.team) != team) {
      if (!change_team) {
        return std::unexpected("player's hero is on another team, and moving it is unavailable");
      }
      change_team.MovePawn(controller, pawn, team);
    }
    std::fprintf(stderr,
                 "[modlock] player respawn requested: slot=%d generation=%u hero_handle=%u\n", slot,
                 generation, handle);
    respawn(pawn, true);
  }
  return {};
}

std::expected<void, std::string> PawnObserver::MovePlayer(int32_t slot, uint32_t generation,
                                                          int32_t team,
                                                          ChangeTeamKeepingHero change_team) {
  // Check the request and the connection.
  if (!IsPlayingTeam(team) || !change_team || !seams_.slot_state) {
    return std::unexpected("player team change unavailable");
  }
  const auto connection = seams_.slot_state(slot);
  if (!connection.occupied || connection.generation != generation) {
    return std::unexpected("player connection changed before team change");
  }
  auto current = ControllerOfSlot(slot);
  if (!current) {
    return std::unexpected(current.error());
  }
  auto [controller, list] = *current;

  // Only a hero changes sides; a player with none joins through hero selection.
  const auto hero = ReadAt<uint32_t>(controller, *layout_.hero_pawn_handle);
  const uint8_t from = controller[layout_.team];
  auto* pawn = static_cast<unsigned char*>(EntityOfHandle(list, hero));
  if (from < kFirstPlayingTeam || !pawn) {
    return std::unexpected("player has no hero to move; select one on the team instead");
  }
  if (from != team || pawn[layout_.team] != team) {
    std::fprintf(stderr, "[modlock] player team change: slot=%d generation=%u team=%u->%d\n", slot,
                 generation, from, team);
    change_team.Move(controller, pawn, team);
  }
  return {};
}

std::expected<void, std::string> PawnObserver::EliminatePlayer(int32_t slot, uint32_t generation,
                                                               const NativeDamage& damage) {
  // Kill the hero of this connection and confirm it died.
  const auto sample = Observe(slot);
  if (!sample || sample->session_generation != generation) {
    return std::unexpected("elimination player observation is absent or stale");
  }
  auto killed = damage.Kill(sample->pawn);
  if (!killed) {
    return killed;
  }
  const auto after = Observe(slot);
  if (!after || after->session_generation != generation || after->health > 0) {
    return std::unexpected("native elimination did not produce an observed dead pawn");
  }
  return {};
}

}  // namespace modlock::gameinterop
