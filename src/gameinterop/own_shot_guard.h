#pragma once

#include <cstdint>
#include <expected>
#include <memory>
#include <string>

#include "modlock/export.h"
#include "modlock/gameinterop/game_symbols.h"

namespace modlock::gameinterop {

// OwnShotGuard decides which layers a hero's shot skips. The game keeps a
// bullet off its shooter by skipping the shooter's whole team. Friendly fire
// lifts that skip, but the state can be gone at the moment a hero fires, so the
// guard also lifts it for every hero in free-for-all. A bullet without the skip
// can stop at the shooter's own head, so the guard names the shooter as the
// entity it ignores.
//
// A bullet of a player in a squad then flies through the squad, as a stock
// bullet flies through a team. The layers cannot say that, so the guard answers
// for each entity on the bullet's way. Without that hook a squad stops and takes
// its own bullets, and the log says so.
//
// Every other bullet stays as the game made it. Install on
// the engine thread and retain until the engine stops; only one guard may be
// installed.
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

// SkippedLayers returns the layers bullet skips, given the ones the game is
// about to store. It lifts the team skip when free_for_all says the shooter is
// a hero in free-for-all. With no team skipped, it makes bullet ignore the
// shooter that shot names. A bullet that already ignores an entity keeps it,
// and one that seeks allies or skips no team by design is left alone.
MODLOCK_API uint64_t SkippedLayers(void* bullet, const void* shot, uint64_t excluded,
                                   bool free_for_all);

}  // namespace modlock::gameinterop
