#pragma once

#include <cstdint>
#include <expected>
#include <map>
#include <string>

namespace modlock::wasm {

// HandoffState holds what a mod's running build hands the next one, for the
// game and for each player. It outlives instances, but lives only in memory.
class HandoffState {
 public:
  // SetGame replaces the game's state. It fails past the size limit, which the
  // mod's memory limit does not cover, as does SetPlayer.
  std::expected<void, std::string> SetGame(std::string text);

  // SetPlayer replaces the state of the player in slot, whose account is
  // steam_id. Empty text, or an account of zero, as a bot has, keeps none.
  std::expected<void, std::string> SetPlayer(int32_t slot, uint64_t steam_id, std::string text);

  // Game returns the game's state, or empty.
  const std::string& Game() const { return game_; }

  // Player returns the state kept for steam_id in slot, or empty.
  std::string Player(int32_t slot, uint64_t steam_id) const;

  // Leave drops the state of the player who left slot.
  void Leave(int32_t slot) { players_.erase(slot); }

  // Clear drops everything.
  void Clear();

 private:
  // Entry is one player's state and the account it belongs to.
  struct Entry {
    uint64_t steam_id;
    std::string text;
  };

  std::string game_;
  std::map<int32_t, Entry> players_;
};

}  // namespace modlock::wasm
