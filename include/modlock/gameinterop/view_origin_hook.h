#pragma once

#include <array>
#include <cstdint>
#include <expected>
#include <functional>
#include <optional>
#include <string>

#include "modlock/export.h"

namespace modlock::gameinterop {

// ViewOriginHook moves the point the engine tests a player's visibility from.
// CheckTransmit asks each player's controller for a view origin, and sends the
// player what is visible from there: by default the hero's eye, or the entity
// a camera-target-override modifier on the hero names. The hook patches that
// virtual of CCitadelPlayerController and asks each installed source, oldest
// first, for the player's origin; the first answer wins, and with none the
// game's own origin stands. Several hooks may exist at once: the first patches
// the slot and the last one destroyed restores it. Install, the sources and
// destruction belong to the engine thread.
class MODLOCK_API ViewOriginHook {
 public:
  // Source returns where the player in slot sees from, or none to leave the
  // game's origin. It runs inside the engine's transmit pass, once per player
  // per network update, so it must not allocate or call into the engine.
  using Source = std::function<std::optional<std::array<float, 3>>(int32_t slot)>;

  // Install hooks the view-origin slot of controller's dispatch table, which
  // every player controller shares, and adds source. controller is any live
  // CCitadelPlayerController. Failure names the missing piece.
  static std::expected<ViewOriginHook, std::string> Install(void* controller, Source source);

  ViewOriginHook(ViewOriginHook&& other) noexcept;
  ViewOriginHook& operator=(ViewOriginHook&& other) noexcept;
  ~ViewOriginHook();
  ViewOriginHook(const ViewOriginHook&) = delete;
  ViewOriginHook& operator=(const ViewOriginHook&) = delete;

 private:
  // Private by construction: only Install builds one, around a registered
  // source.
  explicit ViewOriginHook(uint64_t id);

  // Reset removes the source, and restores the slot after the last one.
  void Reset();

  // id_ names the source in the shared list; zero once moved from.
  uint64_t id_ = 0;
};

}  // namespace modlock::gameinterop
