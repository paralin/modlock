#include <cstdio>
#include <cstring>

#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/native_damage.h"
#include "modlock/gameinterop/pawn_observer.h"
#include "pawn_observer_internal.h"

namespace modlock::gameinterop {

std::expected<std::pair<unsigned char*, unsigned char*>, std::string>
PawnObserver::ControllerOfSlot(int32_t slot) {
  // Check the slot and the layout.
  if (!IsPlayerSlot(slot) || !seams_.entity_system) {
    return std::unexpected("player controller unavailable");
  }
  if (auto resolved = ResolveLayout(); !resolved) {
    return std::unexpected(resolved.error());
  }
  if (!layout_.hero_pawn_handle) {
    return std::unexpected("native hero pawn handle unavailable");
  }

  // Find the controller at index slot + 1.
  auto system = seams_.entity_system();
  if (!system) {
    return std::unexpected(system.error());
  }
  auto* list = EntityListOf(*system);
  auto* identity = IdentityOfIndex(list, slot + 1);
  auto* controller = identity ? static_cast<unsigned char*>(InstanceOf(identity)) : nullptr;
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

std::expected<void, std::string> PawnObserver::RespawnPlayer(int32_t slot, uint32_t generation,
                                                             RespawnPawn respawn) {
  // Check the request and the connection.
  if (!IsPlayerSlot(slot) || !respawn || !seams_.slot_state || !seams_.entity_system) {
    return std::unexpected("native player respawn unavailable");
  }
  const auto connection = seams_.slot_state(slot);
  if (!connection.occupied || connection.generation != generation) {
    return std::unexpected("player connection changed before respawn");
  }
  if (auto resolved = ResolveLayout(); !resolved) {
    return resolved;
  }
  if (!layout_.hero_pawn_handle) {
    return std::unexpected("native hero pawn handle unavailable");
  }

  // Find the player's controller.
  auto system = seams_.entity_system();
  if (!system) {
    return std::unexpected(system.error());
  }
  auto* controller_identity = IdentityOfIndex(EntityListOf(*system), slot + 1);
  auto* controller = controller_identity ? InstanceOf(controller_identity) : nullptr;
  if (!controller) {
    return std::unexpected("player controller unavailable");
  }

  // Find its hero pawn.
  uint32_t handle = 0;
  std::memcpy(&handle, static_cast<const char*>(controller) + *layout_.hero_pawn_handle,
              sizeof(handle));
  auto* identity = IdentityOfHandle(EntityListOf(*system), handle);
  auto* pawn = identity ? InstanceOf(identity) : nullptr;
  if (!pawn) {
    return std::unexpected("player hero pawn unavailable");
  }

  // A pawn without a hero is the game's placeholder for a player who has not
  // been given one; respawning it only prints "unknown respawned" and leaves
  // it without a hero.
  uint32_t hero_id = 0;
  std::memcpy(&hero_id, static_cast<const char*>(pawn) + layout_.hero_id, sizeof(hero_id));
  if (hero_id == 0) {
    return std::unexpected("player has no hero to respawn; select one first");
  }

  // Respawn a dead hero.
  int32_t health = 0;
  std::memcpy(&health, static_cast<const char*>(pawn) + layout_.health, sizeof(health));
  if (health <= 0) {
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
  if (team < 2 || team > 3 || !change_team || !seams_.slot_state) {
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
  uint32_t hero = 0;
  std::memcpy(&hero, controller + *layout_.hero_pawn_handle, sizeof(hero));
  const uint8_t from = controller[layout_.team];
  auto* identity = IdentityOfHandle(list, hero);
  auto* pawn = identity ? static_cast<unsigned char*>(InstanceOf(identity)) : nullptr;
  if (from < 2 || !pawn) {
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
