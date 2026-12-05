#pragma once

#include <expected>
#include <memory>
#include <string>

#include "modlock/export.h"
#include "modlock/gameinterop/game_symbols.h"

namespace modlock::gameinterop {

// BotHeroGuard patches the stock bot AI to honor citadel_allow_duplicate_heroes.
// Normally in solo bot matches, the AI clears a bot's hero every ~1s if a human
// uses the same hero, ignoring that convar. When installed and the convar is
// enabled, the guard hides human heroes from that check so bots keep duplicate
// heroes; when disabled, stock behavior applies. Install on the
// engine thread before play and retain until the engine stops; only one guard
// may be installed.
class MODLOCK_API BotHeroGuard {
 public:
  static std::expected<BotHeroGuard, std::string> Install(const ModuleImage& server);
  BotHeroGuard(BotHeroGuard&&) noexcept;
  BotHeroGuard& operator=(BotHeroGuard&&) noexcept;
  ~BotHeroGuard();

 private:
  struct Impl;
  explicit BotHeroGuard(std::unique_ptr<Impl> impl);
  std::unique_ptr<Impl> impl_;
};

}  // namespace modlock::gameinterop
