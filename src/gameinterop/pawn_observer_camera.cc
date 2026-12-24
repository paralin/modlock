#include <cstring>

#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/pawn_observer.h"
#include "pawn_observer_internal.h"

namespace modlock::gameinterop {

std::expected<void*, std::string> PawnObserver::CameraPawnForSlot(
    int32_t slot, const PlayerSelectionCalls& calls) {
  // Resolve the player's controller.
  auto current = ControllerOfSlot(slot);
  if (!current) {
    return std::unexpected(current.error());
  }

  // Read its active pawn and its hero.
  auto [controller, list] = *current;
  uint32_t handle = 0;
  uint32_t hero = 0;
  std::memcpy(&handle, controller + layout_.pawn_handle, sizeof(handle));
  std::memcpy(&hero, controller + *layout_.hero_pawn_handle, sizeof(hero));
  auto* identity = IdentityOfHandle(list, handle);
  void* pawn = identity ? InstanceOf(identity) : nullptr;

  // A spectator's pawn is its camera, and so is any pawn other than the hero:
  // an earlier watch's camera or the game's own camera after the hero died.
  if (controller[layout_.team] == 1 || (pawn && handle != hero)) {
    if (!pawn) {
      return std::unexpected("the player's camera is not ready");
    }
    return pawn;
  }

  // The game turns a living hero's camera back to the hero, so a watch that
  // asks every frame binds the camera it recorded again. Spawning another
  // each time would leave the one before it in the world.
  if (const auto earlier = cameras_.find(slot); earlier != cameras_.end() && calls.set_pawn) {
    auto* recorded = IdentityOfHandle(list, earlier->second);
    if (void* camera = recorded ? InstanceOf(recorded) : nullptr) {
      calls.set_pawn(controller, camera, false, false, false, false);
      std::memcpy(&handle, controller + layout_.pawn_handle, sizeof(handle));
      if (handle == earlier->second) {
        return camera;
      }
    } else {
      cameras_.erase(earlier);
    }
  }

  // A player with a hero watches through a camera of its own while the hero
  // stays where it stands, as the game binds one when the hero dies. Record
  // whatever camera the spawn bound, even one the watch then refuses, so
  // ReturnToHero removes it.
  if (!calls.spawn_observer) {
    return std::unexpected("native camera unavailable");
  }
  void* created = calls.spawn_observer(controller);
  current = ControllerOfSlot(slot);
  if (!current) {
    return std::unexpected(current.error());
  }

  // Record the camera now bound, and accept it only if the spawn made it.
  std::memcpy(&handle, current->first + layout_.pawn_handle, sizeof(handle));
  identity = IdentityOfHandle(current->second, handle);
  pawn = identity ? InstanceOf(identity) : nullptr;
  if (pawn && handle != hero) {
    cameras_.insert_or_assign(slot, handle);
  }
  if (!created || pawn != created) {
    return std::unexpected("the player's camera is not ready");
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

  // Read the player's active pawn and hero.
  auto [controller, list] = *current;
  uint32_t handle = 0;
  uint32_t hero = 0;
  std::memcpy(&handle, controller + layout_.pawn_handle, sizeof(handle));
  std::memcpy(&hero, controller + *layout_.hero_pawn_handle, sizeof(hero));

  // Read the hero's health.
  auto* identity = IdentityOfHandle(list, hero);
  void* pawn = identity ? InstanceOf(identity) : nullptr;
  int32_t health = 0;
  if (pawn) {
    std::memcpy(&health, static_cast<const char*>(pawn) + layout_.health, sizeof(health));
  }

  // A spectator has no hero to return to, and a dead hero's respawn returns
  // the player once the game binds it; until then the camera stays bound.
  if (controller[layout_.team] == 1 || handle == hero || !pawn || health <= 0) {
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
