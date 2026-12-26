#pragma once

#include <cstdint>

#include "modlock/export.h"

namespace modlock::gameinterop {

// The squads of a free-for-all. Players in one squad are allies, and a player
// in squad 0 is alone. This table is the only place that holds them: the game's
// rules (PairOf) and what each client is sent (TeamViews) both read it.
//
// The engine thread writes it. The snapshot threads read it too.

// SetSquad puts the player slot in a squad. A slot no player can have is
// ignored.
MODLOCK_API void SetSquad(int32_t slot, uint8_t squad);

// SquadOf returns the squad of a player slot, or 0 for a slot no player can
// have.
MODLOCK_API uint8_t SquadOf(int32_t slot);

// HasSquads returns whether any player is in a squad.
MODLOCK_API bool HasSquads();

// SameSquad returns whether two different player slots are in one squad.
MODLOCK_API bool SameSquad(int32_t slot, int32_t other);

}  // namespace modlock::gameinterop
