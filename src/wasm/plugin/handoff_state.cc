//go:build deps_only

#include "wasm/plugin/handoff_state.h"

#include <format>
#include <utility>

namespace modlock::wasm {
namespace {

// kHandoffLimit is the most bytes of handoff state a mod holds for the game
// or for one player.
constexpr size_t kHandoffLimit = 64 * 1024;

// CheckSize fails when text passes the limit.
std::expected<void, std::string> CheckSize(const std::string& text) {
  if (text.size() > kHandoffLimit) {
    return std::unexpected(std::format("handoff state of {} bytes passes the limit of {}",
                                       text.size(), kHandoffLimit));
  }
  return {};
}

}  // namespace

std::expected<void, std::string> HandoffState::SetGame(std::string text) {
  if (auto fits = CheckSize(text); !fits) {
    return fits;
  }
  game_ = std::move(text);
  return {};
}

std::expected<void, std::string> HandoffState::SetPlayer(int32_t slot, uint64_t steam_id,
                                                         std::string text) {
  if (auto fits = CheckSize(text); !fits) {
    return fits;
  }
  if (steam_id == 0 || text.empty()) {
    players_.erase(slot);
    return {};
  }
  players_.insert_or_assign(slot, Entry{.steam_id = steam_id, .text = std::move(text)});
  return {};
}

std::string HandoffState::Player(int32_t slot, uint64_t steam_id) const {
  const auto found = players_.find(slot);
  return found != players_.end() && found->second.steam_id == steam_id ? found->second.text
                                                                       : std::string();
}

void HandoffState::Clear() {
  game_.clear();
  players_.clear();
}

}  // namespace modlock::wasm
