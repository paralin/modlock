#include "gameinterop/entities/entity_list.h"
#include "gameinterop/live_memory.h"
#include "gameinterop/pawn/pawn_observer_internal.h"
#include "modlock/gameinterop/pawn_observer.h"
#include "modlock/gameinterop/player_teams.h"

namespace modlock::gameinterop {

namespace {

constexpr char kCameraNotReady[] = "the player's camera is not ready";

}  // namespace

std::expected<void*, std::string> PawnObserver::CameraPawnForSlot(
    int32_t slot, const PlayerSelectionCalls& calls) {
  // Read the player's active pawn and hero.
  const auto current = ControllerOfSlot(slot);
  if (!current) {
    return std::unexpected(current.error());
  }
  const auto [controller, list] = *current;
  const auto handle = ReadAt<uint32_t>(controller, layout_.pawn_handle);
  const auto hero = ReadAt<uint32_t>(controller, *layout_.hero_pawn_handle);
  void* pawn = EntityOfHandle(list, handle);

  // A spectator's pawn is its camera, and so is any pawn other than the hero:
  // an earlier watch's camera or the game's own camera after the hero died.
  if (controller[layout_.team] == kSpectatorTeam || (pawn && handle != hero)) {
    if (!pawn) {
      return std::unexpected(kCameraNotReady);
    }
    return pawn;
  }

  // The game turns a living hero's camera back to the hero, so a watch that
  // asks every frame binds the camera it recorded again. Spawning another
  // each time would leave the one before it in the world.
  if (void* camera = RebindCamera(slot, controller, list, calls)) {
    return camera;
  }
  return SpawnCamera(slot, controller, hero, calls);
}

void* PawnObserver::RebindCamera(int32_t slot, unsigned char* controller,
                                 unsigned char* entity_list, const PlayerSelectionCalls& calls) {
  const auto recorded = cameras_.find(slot);
  if (recorded == cameras_.end() || !calls.set_pawn) {
    return nullptr;
  }
  void* camera = EntityOfHandle(entity_list, recorded->second);
  if (!camera) {
    cameras_.erase(recorded);
    return nullptr;
  }
  calls.set_pawn(controller, camera, false, false, false, false);
  return ReadAt<uint32_t>(controller, layout_.pawn_handle) == recorded->second ? camera : nullptr;
}

std::expected<void*, std::string> PawnObserver::SpawnCamera(int32_t slot, unsigned char* controller,
                                                            uint32_t hero,
                                                            const PlayerSelectionCalls& calls) {
  // A player with a hero watches through a camera of its own while the hero
  // stays where it stands, as the game binds one when the hero dies.
  if (!calls.spawn_observer) {
    return std::unexpected("native camera unavailable");
  }
  void* created = calls.spawn_observer(controller);
  const auto current = ControllerOfSlot(slot);
  if (!current) {
    return std::unexpected(current.error());
  }

  // Record whatever camera the spawn bound, even one the watch then refuses,
  // so ReturnToHero removes it. Accept it only if the spawn made it.
  const auto handle = ReadAt<uint32_t>(current->first, layout_.pawn_handle);
  void* pawn = EntityOfHandle(current->second, handle);
  if (pawn && handle != hero) {
    cameras_.insert_or_assign(slot, handle);
  }
  if (!created || pawn != created) {
    return std::unexpected(kCameraNotReady);
  }
  return pawn;
}

std::expected<uint32_t, std::string> PawnObserver::ReturnToHero(int32_t slot,
                                                                const PlayerSelectionCalls& calls) {
  // The controller's binding decides whether to return, and the record decides
  // what to remove: any pawn bound in place of a living hero returns the player
  // to it, but only a camera this observer recorded is handed back for removal.
  // Right after a respawn the hero has health while the controller can still be
  // bound to the game's own camera; removing that pawn mid-respawn leaves the
  // player with a hero that never finishes spawning.
  const auto camera = cameras_.find(slot);
  const uint32_t owned = camera == cameras_.end() ? 0 : camera->second;
  auto current = ControllerOfSlot(slot);
  if (!current) {
    cameras_.erase(slot);
    return std::unexpected(current.error());
  }

  // Read the player's active pawn, and the hero and its health.
  auto [controller, list] = *current;
  const auto handle = ReadAt<uint32_t>(controller, layout_.pawn_handle);
  const auto hero = ReadAt<uint32_t>(controller, *layout_.hero_pawn_handle);
  void* pawn = EntityOfHandle(list, hero);
  const auto health = pawn ? ReadAt<int32_t>(pawn, layout_.health) : 0;

  // A spectator has no hero to return to, and a dead hero's respawn returns
  // the player once the game binds it; until then the camera stays bound.
  if (controller[layout_.team] == kSpectatorTeam || handle == hero || !pawn || health <= 0) {
    if (owned == handle && handle != hero) {
      return 0;
    }
    cameras_.erase(slot);
    return owned;
  }
  if (!calls.set_pawn) {
    return std::unexpected("the player's hero is not ready");
  }
  calls.set_pawn(controller, pawn, false, false, false, false);
  cameras_.erase(slot);
  return owned == handle ? handle : 0;
}

std::vector<int32_t> PawnObserver::WatchingSlots() const {
  std::vector<int32_t> slots;
  for (const auto& [slot, camera] : cameras_) {
    slots.push_back(slot);
  }
  return slots;
}

}  // namespace modlock::gameinterop
