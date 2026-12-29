#pragma once

#include <cstdint>
#include <expected>
#include <optional>
#include <string>
#include <variant>

#include "src/wasm/match.pb.h"
#include "wasm/core/lifetime.h"
#include "wasm/core/module.h"
#include "wasm/host_service.gen.h"

namespace modlock::wasm {

class GameServices;

// Match is a mod's hold on the match: the clock it holds at a time and the
// pause it set. Clear releases both, so a stopped mod leaves the match running
// on its own clock.
class Match final : public Module, public MatchCalls {
 public:
  // services and world outlive the match.
  Match(GameServices& services, WorldSource& world) : services_(services), world_(world) {}

  std::expected<void, std::string> Pause(const wasm::PauseRequest& request) override;
  std::expected<wasm::MatchClockResponse, std::string> MatchClock() override;
  std::expected<void, std::string> HoldMatchClock(
      const wasm::HoldMatchClockRequest& request) override;
  std::expected<wasm::RiftResponse, std::string> Rift() override;
  std::expected<void, std::string> StartRift(const wasm::StartRiftRequest& request) override;

  // Frame sets the held clock again, since the game advances it each frame.
  void Frame() override;

 private:
  // HoldClock sets the held match clock again; a hold the game refuses ends.
  void HoldClock();

  // SetPaused pauses or resumes the game.
  std::expected<void, std::string> SetPaused(bool paused);

  // ReplicateClock sends the restored match clock to every client. The start
  // time lives in the game rules, which clients receive through the rules
  // entity; a plain write there reaches only clients that join later.
  std::expected<void, std::string> ReplicateClock();

  GameServices& services_;
  WorldSource& world_;
  // paused_ is held while the mod has the game paused; held_clock_ is the
  // match time the mod holds.
  Single<std::monostate, WorldLife{.world_ending = kDrop, .clear = kUndo}> paused_{
      *this, [this](std::monostate&) { static_cast<void>(SetPaused(false)); }};
  Single<float, WorldLife{.world_ending = kDrop, .clear = kDrop}> held_clock_{*this};
  // rules_entity_ is the handle of the game rules entity, found on first use.
  uint32_t rules_entity_ = 0;
};

}  // namespace modlock::wasm
