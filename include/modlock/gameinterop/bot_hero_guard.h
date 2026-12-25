#pragma once

#include <expected>
#include <memory>
#include <string>

#include "modlock/export.h"
#include "modlock/gameinterop/game_symbols.h"

namespace modlock::gameinterop {

// BotHeroGuard lets bots keep their heroes while citadel_allow_duplicate_heroes
// is on. In a solo bot match the stock game ignores that convar in two places
// and takes a bot's hero for a player who has the same one: about once a second
// as the bot thinks, and at once when the player gets the hero. While the
// convar is on, the guard skips both; while it is off, the game is stock.
// Install logs a check it cannot guard and fails only when it can guard
// neither. Install on the engine thread before play and retain until the engine
// stops; only one guard may be installed.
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
