#pragma once

#include <cstdint>
#include <expected>
#include <string>
#include <string_view>

#include "modlock/export.h"

namespace modlock::gameinterop {

// SoundEvents looks up the sound events the server loaded from the game's
// files. Clients play a sound by its event's hash, and a client that does not
// know the hash plays nothing and tells nobody. A name the server does not have
// is mistyped, or an event that content mounted on a player's client adds.
class MODLOCK_API SoundEvents {
 public:
  // Resolve finds the loaded sound system's event manager.
  static std::expected<SoundEvents, std::string> Resolve();

  // Has reports whether the server has an event of this name, in any case. It
  // runs on the engine thread.
  bool Has(std::string_view name) const;

 private:
  // Find returns the event with a name's hash, or null. It logs a miss itself
  // when warn is set.
  using Find = void* (*)(void* manager, uint32_t name, bool warn);

  void* manager_ = nullptr;
  Find find_ = nullptr;
};

}  // namespace modlock::gameinterop
