#include "wasm/world/sight.h"

#include <algorithm>
#include <array>
#include <utility>

#include "modlock/gameinterop/connection_tracker.h"
#include "wasm/players/camera.h"

namespace modlock::wasm {

Result<> Sight::Transmit() {
  if (!transmit_) {
    MODLOCK_TRY(hook, gameinterop::TransmitHook::Install([this](gameinterop::TransmitSet& set) {
                  for (auto* transmitter : transmitters_) {
                    transmitter->Withhold(set, *this);
                  }
                }));
    transmit_ = std::move(*hook);
  }
  return {};
}

Result<> Sight::ViewOrigins(void* controller) {
  if (!view_origins_) {
    // The first mod camera that moved the player's view answers.
    MODLOCK_TRY(hook, gameinterop::ViewOriginHook::Install(
                          controller, [this](int32_t slot) -> std::optional<std::array<float, 3>> {
                            for (const auto* camera : cameras_) {
                              if (auto origin = camera->ViewOrigin(slot)) {
                                return origin;
                              }
                            }
                            return std::nullopt;
                          }));
    view_origins_ = std::move(*hook);
  }
  return {};
}

bool Sight::WatchesInside(int32_t slot, uint64_t apart) const {
  return std::ranges::any_of(cameras_, [&](const Camera* camera) {
    const auto target = camera->WatchedSlot(slot);
    return target && gameinterop::IsPlayerSlot(*target) && ((apart >> *target) & 1);
  });
}

}  // namespace modlock::wasm
