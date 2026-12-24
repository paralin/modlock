#include "wasm/world/match.h"

#include <iostream>

#include "try.h"
#include "wasm/core/services.h"
#include "wasm/core/values.h"

namespace modlock::wasm {

Result<> Match::Pause(const wasm::PauseRequest& request) {
  return SetPaused(request.paused());
}

Result<> Match::SetPaused(bool paused) {
  // Pause or resume the game, and remember it.
  MODLOCK_TRY(pause, services_.pause());
  MODLOCK_CHECK((*pause)->Set(paused));
  paused_ = paused;
  return {};
}

Result<wasm::MatchClockResponse> Match::MatchClock() {
  // Resolve the match clock and the server's time.
  MODLOCK_TRY(clock, services_.clock());
  MODLOCK_TRY(server, services_.server());
  MODLOCK_TRY(now, (*server)->ReadClock());

  // Read the match clock in seconds.
  MODLOCK_TRY(seconds, (*clock)->Read(now->current_time, now->interval));
  wasm::MatchClockResponse response;
  response.set_seconds(*seconds);
  return response;
}

Result<> Match::HoldMatchClock(const wasm::HoldMatchClockRequest& request) {
  // No seconds releases the hold.
  if (!request.has_seconds()) {
    held_clock_.reset();
    return {};
  }

  // Hold the clock at the requested seconds.
  MODLOCK_CHECK(services_.clock());
  held_clock_ = request.seconds();
  HoldClock();
  return {};
}

void Match::Frame() {
  HoldClock();
}

void Match::HoldClock() {
  // Read the clock while a hold is set.
  if (!held_clock_) {
    return;
  }
  auto clock = services_.clock();
  auto server = services_.server();
  if (!clock || !server) {
    return;
  }
  auto now = (*server)->ReadClock();
  if (!now) {
    return;
  }

  // A hold the game refuses ends with a log line instead of every frame.
  auto held = (*clock)->Restore(*held_clock_, now->current_time, now->interval);
  if (held) {
    held = ReplicateClock();
  }
  if (!held) {
    std::cerr << "[modlock] match clock hold ended: " << held.error() << "\n";
    held_clock_.reset();
  }
}

Result<> Match::ReplicateClock() {
  auto rules = LiveEntity(rules_entity_);
  if (!rules) {
    // Find the rules entity once.
    MODLOCK_TRY(world, world_.Entities());
    MODLOCK_TRY(found, (*world)->Find("citadel_gamerules"));
    if (found->empty()) {
      return std::unexpected("the game has no rules entity");
    }
    rules_entity_ = found->front();
    MODLOCK_CHECK(rules = LiveEntity(rules_entity_));
  }
  if (!gameinterop::NotifyEntityStateChanged(*rules)) {
    return std::unexpected("match clock replication is unavailable");
  }
  return {};
}

void Match::WorldEnding() {
  held_clock_.reset();
  paused_ = false;
}

void Match::Clear() {
  held_clock_.reset();
  if (paused_) {
    static_cast<void>(SetPaused(false));
  }
}

Result<wasm::RiftResponse> Match::Rift() {
  // Read the rift's state.
  MODLOCK_TRY(rift, services_.rift());
  MODLOCK_TRY(state, (*rift)->Read());

  // Copy the scoring state into the response.
  wasm::RiftResponse response;
  auto* out = response.mutable_state();
  out->set_scoring_team(state->scoring_team);
  out->set_scoring_time(state->scoring_time);
  out->set_cash_in_started(state->cash_in_started);

  // Copy the spawn timing.
  out->set_give_up_time(state->give_up_time);
  out->set_next_spawn(state->next_spawn);
  out->set_spawn_window(state->spawn_window);
  return response;
}

Result<> Match::StartRift(const wasm::StartRiftRequest& request) {
  MODLOCK_TRY(rift, services_.rift());
  return (*rift)->StartAt(Floats(request.position()));
}

}  // namespace modlock::wasm
