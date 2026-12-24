//go:build deps_only

#include "wasm/camera/camera.h"

#include <array>
#include <optional>

#include "modlock/gameinterop/connection_tracker.h"
#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/native_memory.h"
#include "wasm/game/game.h"
#include "wasm/game/game_internal.h"

namespace modlock::wasm {

Camera::Camera(GameServices& services, Roster& players, World& world, ModifierHolds& modifiers)
    : services_(services), players_(players), world_(world), modifiers_(modifiers) {
  services_.CameraSources().Add(this);
}

Camera::~Camera() {
  services_.CameraSources().Remove(this);
}

std::optional<int32_t> Camera::WatchedSlot(int32_t slot) const {
  const auto watched = watched_.find(slot);
  if (watched == watched_.end()) {
    return std::nullopt;
  }
  return players_.Observer().SlotOfPawn(watched->second);
}

std::optional<std::array<float, 3>> Camera::ViewOrigin(int32_t slot) const {
  if (!gameinterop::IsPlayerSlot(slot) || !views_[slot]) {
    return std::nullopt;
  }
  return views_[slot]->origin;
}

void Camera::Frame() {
  for (int32_t slot = 0; slot < gameinterop::kMaxPlayerSlots; ++slot) {
    // A camera whose entity the mod or the world removed closes.
    const auto& view = views_[slot];
    if (!view) {
      continue;
    }
    if (!LiveEntity(view->camera) || (view->lead && !LiveEntity(*view->lead))) {
      Close(slot);
      continue;
    }

    // The override freezes the hero's movement each time it attaches, as
    // after a respawn, so a camera that keeps the controls clears it again.
    if (view->keep_controls) {
      FreezeControls(slot, false);
    }
  }
}

void Camera::WorldEnding() {
  // The engine frees the cameras with the world, and the holds end with it.
  views_.fill(std::nullopt);
}

void Camera::Leave(int32_t slot) {
  Close(slot);
  watched_.erase(slot);
}

void Camera::Clear() {
  // Close every entity camera.
  for (int32_t slot = 0; slot < gameinterop::kMaxPlayerSlots; ++slot) {
    Close(slot);
  }

  // Return every watching player's camera to their hero.
  for (const auto slot : players_.Observer().WatchingSlots()) {
    players::PlayerRequest request;
    request.set_player(slot);
    static_cast<void>(Unwatch(request));
  }
  watched_.clear();
}

std::expected<void, std::string> Camera::Spectate(const players::PlayerRequest& request) {
  // Resolve the selection service and the player in that slot.
  auto selection = services_.Selection();
  if (!selection) {
    return std::unexpected(selection.error());
  }
  const auto state = gameinterop::ConnectionTracker::StateForSlot(request.player());
  if (!state.occupied) {
    return std::unexpected("no player is in that slot");
  }

  watched_.erase(request.player());
  auto selected = players_.Observer().SelectPlayer(request.player(), state.xuid, state.generation,
                                                   1, {}, **selection);
  if (!selected) {
    return selected;
  }
  Close(request.player());
  return {};
}

// The observer modes of ObserverMode_t that a camera here uses.
constexpr uint8_t kObserveInEye = 2;
constexpr uint8_t kObserveChase = 3;
constexpr uint8_t kObserveRoaming = 4;

std::expected<void*, std::string> Camera::ObserveFrom(int32_t slot, uint8_t mode, uint32_t target) {
  // Find the camera pawn of the player's slot.
  auto selection = services_.Selection();
  if (!selection) {
    return std::unexpected(selection.error());
  }
  auto pawn = players_.Observer().CameraPawnForSlot(slot, **selection);
  if (!pawn) {
    return std::unexpected(pawn.error());
  }

  // Read the pawn's observer services.
  auto services = services_.Field("CBasePlayerPawn", "m_pObserverServices");
  if (!services) {
    return std::unexpected(services.error());
  }
  unsigned char* observer = nullptr;
  if (!gameinterop::ReadNative(static_cast<unsigned char*>(*pawn) + services->offset, &observer,
                               sizeof(observer)) ||
      observer == nullptr) {
    return std::unexpected("the player's camera has no observer services");
  }

  // Resolve the observer target and mode fields.
  auto target_field = services_.Field("CPlayer_ObserverServices", "m_hObserverTarget");
  if (!target_field) {
    return std::unexpected(target_field.error());
  }
  auto mode_field = services_.Field("CPlayer_ObserverServices", "m_iObserverMode");
  if (!mode_field) {
    return std::unexpected(mode_field.error());
  }

  // Set the mode and target, and replicate them. A watch repeats every frame,
  // so a camera already aimed this way sends nothing.
  uint32_t aimed = 0;
  uint8_t observing = 0;
  if (gameinterop::ReadNative(observer + target_field->offset, &aimed, sizeof(aimed)) &&
      gameinterop::ReadNative(observer + mode_field->offset, &observing, sizeof(observing)) &&
      aimed == target && observing == mode) {
    return *pawn;
  }
  if (!gameinterop::WriteNative(observer + target_field->offset, &target, sizeof(target)) ||
      !gameinterop::WriteNative(observer + mode_field->offset, &mode, sizeof(mode))) {
    return std::unexpected("cannot aim the spectator's camera");
  }
  if (!gameinterop::NotifyEntityStateChanged(*pawn)) {
    return std::unexpected("cannot replicate the spectator's camera");
  }
  return *pawn;
}

std::expected<void, std::string> Camera::Watch(const players::WatchRequest& request) {
  // Follow the target in its own view or from behind it.
  if (auto target = LiveEntity(request.target()); !target) {
    return std::unexpected(target.error());
  }
  const auto mode = request.chase() ? kObserveChase : kObserveInEye;
  if (auto camera = ObserveFrom(request.player(), mode, request.target()); !camera) {
    return std::unexpected(camera.error());
  }
  Close(request.player());
  watched_[request.player()] = request.target();
  return {};
}

std::expected<void, std::string> Camera::FreeCamera(const players::FreeCameraRequest& request) {
  // Resolve the teleport that also turns the client's camera.
  auto teleport = services_.Teleport();
  if (!teleport) {
    return std::unexpected(teleport.error());
  }

  // Roam with no target, then place the camera at the requested pose.
  watched_.erase(request.player());
  auto camera = ObserveFrom(request.player(), kObserveRoaming, gameinterop::kInvalidEHandleIndex);
  if (!camera) {
    return std::unexpected(camera.error());
  }
  const auto position = Floats(request.position());
  const auto facing = Floats(request.facing());
  (*teleport)(nullptr, *camera, position.data(), facing.data());
  Close(request.player());
  return {};
}

std::expected<void, std::string> Camera::Unwatch(const players::PlayerRequest& request) {
  return LeaveView(request.player());
}

std::expected<void, std::string> Camera::LeaveView(int32_t slot) {
  Close(slot);
  return ReturnToHero(slot);
}

std::expected<void, std::string> Camera::ReturnToHero(int32_t slot) {
  // Forget a watch, and return a camera bound in place of the hero to it.
  watched_.erase(slot);
  auto selection = services_.Selection();
  if (!selection) {
    return std::unexpected(selection.error());
  }
  auto camera = players_.Observer().ReturnToHero(slot, **selection);
  if (!camera) {
    return std::unexpected(camera.error());
  }
  if (!*camera) {
    return {};
  }

  // Remove the camera entity the player watched through.
  auto world = world_.Entities();
  if (!world) {
    return std::unexpected(world.error());
  }
  static_cast<void>((*world)->RemoveEntity(*camera));
  return {};
}

}  // namespace modlock::wasm
