#pragma once

#include <cstdint>
#include <optional>

#include "modlock/gameinterop/transmit_hook.h"
#include "modlock/gameinterop/view_origin_hook.h"
#include "try.h"
#include "wasm/core/sources.h"

namespace modlock::wasm {

class Camera;
class Sight;

// TransmitSource answers the transmit hook: what a mod hides from a player.
class TransmitSource {
 public:
  // Withhold removes from set the entities the mod hides from set's player.
  // sight answers for every mod's cameras, since a watcher outside a mod's
  // apart players may follow one of them through another mod's camera.
  virtual void Withhold(gameinterop::TransmitSet& set, const Sight& sight) = 0;

 protected:
  ~TransmitSource() = default;
};

// Sight is the host-wide hooks on what each player's client receives. The
// transmit hook withholds what the mods hide from a player, and the
// view-origin hook moves a player's visibility test to their mod camera. Each
// is installed the first time a mod needs it.
class Sight {
 public:
  virtual ~Sight() = default;

  Sources<Camera>& Cameras() { return cameras_; }

  Sources<TransmitSource>& Transmitters() { return transmitters_; }

  // Transmit installs the transmit hook.
  virtual Result<> Transmit();

  // ViewOrigins installs the view-origin hook through controller, any live
  // player controller.
  Result<> ViewOrigins(void* controller);

  // WatchesInside reports whether the player in slot watches, through any
  // mod's camera, a hero among the slots set in apart.
  bool WatchesInside(int32_t slot, uint64_t apart) const;

 private:
  Sources<Camera> cameras_;
  Sources<TransmitSource> transmitters_;
  std::optional<gameinterop::TransmitHook> transmit_;
  std::optional<gameinterop::ViewOriginHook> view_origins_;
};

}  // namespace modlock::wasm
