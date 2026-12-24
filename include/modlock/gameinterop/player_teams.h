#pragma once

#include <cstdint>

namespace modlock::gameinterop {

// The team numbers a player's controller and pawn replicate. A player who has
// not joined yet has team 0.
inline constexpr int32_t kSpectatorTeam = 1;
inline constexpr int32_t kFirstPlayingTeam = 2;
inline constexpr int32_t kLastPlayingTeam = 3;

// IsPlayingTeam reports whether team is one of the two sides of a match.
constexpr bool IsPlayingTeam(int32_t team) {
  return team >= kFirstPlayingTeam && team <= kLastPlayingTeam;
}

}  // namespace modlock::gameinterop
