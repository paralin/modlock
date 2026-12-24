#pragma once

#include <cstdint>
#include <string>

#include "modlock/gameinterop/transmit_hook.h"
#include "try.h"
#include "wasm/core/module.h"
#include "wasm/core/sources.h"
#include "wasm/players/roster.h"
#include "wasm/world/sight.h"

namespace modlock::wasm {

// ApartPlayers keeps a set of players out of sight of everyone else: the
// heroes of the players inside are withheld from every player outside, and
// every other hero from them. The set follows the mod's scope rather than what
// the mod placed, so it survives Clear and world changes.
class ApartPlayers final : public Module, private TransmitSource {
 public:
  // sight and players outlive the apart players.
  ApartPlayers(Sight& sight, const Roster& players)
      : sight_(sight), players_(players), registered_(sight.Transmitters(), this) {}

  // Set keeps the players in the slot bits apart until the next call; zero
  // shows every hero to everyone again.
  Result<> Set(uint64_t slots);

 private:
  void Withhold(gameinterop::TransmitSet& set, const Sight& sight) override;

  Sight& sight_;
  const Roster& players_;
  // apart_ is the slot bits of the players kept out of sight.
  uint64_t apart_ = 0;
  Registration<TransmitSource> registered_;
};

}  // namespace modlock::wasm
