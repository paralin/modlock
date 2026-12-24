#pragma once

#include <cstdint>
#include <expected>
#include <memory>
#include <string>

#include "modlock/export.h"
#include "modlock/gameinterop/game_symbols.h"

namespace modlock::gameinterop {

// OwnShotGuard keeps a hero that holds friendly fire from shooting itself. The
// game keeps a bullet off its shooter by skipping the shooter's whole team, and
// friendly fire lifts that skip, so a bullet can stop at the shooter's own
// head. The guard names the shooter as the entity such a bullet ignores. Every
// other bullet stays as the game made it. Install on the engine thread and
// retain until the engine stops; only one guard may be installed.
class OwnShotGuard {
 public:
  static std::expected<OwnShotGuard, std::string> Install(const ModuleImage& server);
  OwnShotGuard(OwnShotGuard&&) noexcept;
  OwnShotGuard& operator=(OwnShotGuard&&) noexcept;
  ~OwnShotGuard();

 private:
  struct Impl;
  explicit OwnShotGuard(std::unique_ptr<Impl> impl);
  std::unique_ptr<Impl> impl_;
};

// IgnoreShooter makes bullet ignore the shooter that shot names, when the game
// lifted the team skip for friendly fire. excluded is the layers the game is
// about to have the bullet skip. A bullet that already ignores an entity, one
// that seeks allies and one that skips no team by design are left alone.
MODLOCK_API void IgnoreShooter(void* bullet, const void* shot, uint64_t excluded);

}  // namespace modlock::gameinterop
