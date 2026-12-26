#pragma once

#include <chrono>
#include <functional>
#include <string_view>

#include "modlock/engine_host.h"
#include "wasm/runtime/mods.h"

namespace modlock::wasm {

// RestartOffer decides when a mod restarts. A slow event offers the players a
// restart for a while and a stopped instance until one asks, in chat with
// "/restartmod", alone or followed by the mod's name. The host may ask at any
// time. A restart asked for runs on the next frame, or on the first one after
// the running instance releases its hold.
class RestartOffer {
 public:
  using Clock = std::chrono::steady_clock;
  using Now = std::function<Clock::time_point()>;

  static constexpr auto kWarnPeriod = std::chrono::minutes(1);
  static constexpr auto kSlowWindow = std::chrono::minutes(5);

  // mod outlives the offer.
  explicit RestartOffer(LoadedMod& mod, Now now = Clock::now)
      : mod_(mod), now_(std::move(now)) {}

  // Listen hears the players' command for the plugin's lifetime, since a
  // stopped instance has no commands of its own.
  void Listen();

  // HearCommand checks a console command line for the restart command, and
  // reports whether it matched (even if no restart is currently offered).
  bool HearCommand(std::string_view text);

  // Slowed warns the players of a slow event, which held the server's tick,
  // and offers them a restart in case the mod is stuck.
  void Slowed();

  // Stopped offers the restart of a failed instance until a player asks. A
  // restart runs the mod's start on the engine thread, which a mod that keeps
  // failing would hold, so the players choose when it happens.
  void Stopped();

  // Request asks for a restart whether or not one is offered. While the
  // instance holds itself the restart waits for its release, unless force is
  // set. A request while one is pending is the same request; force stops it
  // waiting.
  void Request(bool force, bool held);

  // Pending reports whether a restart was asked for and has not run.
  bool Pending() const { return state_ == State::kAsked || state_ == State::kHeld; }

  // Due reports whether the restart asked for runs now.
  bool Due(bool held) const { return state_ == State::kAsked || (state_ == State::kHeld && !held); }

  // Remind tells the players of a stopped mod again, once a while.
  void Remind();

  // Stopped reports whether the mod is stopped and waiting for a restart.
  bool StoppedState() const { return state_ == State::kStopped; }

  // Withdraw ends the offer, and a request for it.
  void Withdraw() { state_ = State::kNone; }

  // Drop withdraws the offer and stops listening, as the mod stops.
  void Drop();

 private:
  // State is where a restart stands: none offered, a slow event's or a
  // stopped instance's offer, or one asked for, due now or after the hold.
  enum class State { kNone, kSlow, kStopped, kAsked, kHeld };

  // Heard reads one chat line, and takes the request while a restart is
  // offered.
  void Heard(std::string_view text);

  // Warn tells every player in the game what happened to the mod, after its
  // name, since the game's chat goes to one slot at a time.
  void Warn(std::string_view what);

  LoadedMod& mod_;
  Now now_;
  State state_ = State::kNone;
  // slow_until_ is when a slow event's offer ends, and warned_at_ the
  // players' last warning.
  Clock::time_point slow_until_{};
  Clock::time_point warned_at_{};
  Subscription command_;
};

}  // namespace modlock::wasm
