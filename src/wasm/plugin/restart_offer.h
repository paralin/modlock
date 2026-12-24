#pragma once

#include <chrono>
#include <variant>

namespace modlock::wasm {

// RestartOffer is where a restart of one mod stands: none offered, one that a
// slow event or a stopped instance offers the players, or one already asked
// for, which the next frame carries out. It also keeps when the players were
// last warned, so they hear of a mod's trouble at most once a period.
class RestartOffer {
 public:
  using Clock = std::chrono::steady_clock;

  // kWarnPeriod is how often the players hear of a slow or stopped mod.
  static constexpr auto kWarnPeriod = std::chrono::minutes(1);

  // kSlowWindow is how long a slow event keeps the restart offered.
  static constexpr auto kSlowWindow = std::chrono::minutes(5);

  // Slow offers a restart for kSlowWindow from now, unless the mod has stopped
  // or a restart was asked for.
  void Slow(Clock::time_point now);

  // Stop offers a restart until a player asks for one. It reports false when
  // one was already asked for, which still runs on the next frame.
  bool Stop();

  // Ask takes the offered restart and reports whether one was offered.
  bool Ask(Clock::time_point now);

  // Request asks for a restart whether or not one is offered. While held is
  // true the running instance holds itself, and the restart waits for its
  // release unless force is true; force stops a pending one waiting. It
  // reports whether the restart waits.
  bool Request(bool force, bool held);

  // Withdraw ends the offer, and a request for it.
  void Withdraw() { state_ = None{}; }

  // Asked reports whether a restart was asked for, due now or after the hold.
  bool Asked() const {
    return std::holds_alternative<Due>(state_) || std::holds_alternative<Held>(state_);
  }

  // Ready reports whether a restart was asked for and no hold delays it.
  bool Ready(bool held) const {
    return std::holds_alternative<Due>(state_) || (std::holds_alternative<Held>(state_) && !held);
  }

  // Stopped reports whether a stopped instance still offers its restart.
  bool Stopped() const { return std::holds_alternative<Failed>(state_); }

  // WarnDue reports whether kWarnPeriod passed since the last warning.
  bool WarnDue(Clock::time_point now) const { return now - warned_at_ >= kWarnPeriod; }

  // Warned records a warning to the players.
  void Warned(Clock::time_point now) { warned_at_ = now; }

 private:
  struct None {};

  // Slowed is the offer a slow event made, until a deadline.
  struct Slowed {
    Clock::time_point until;
  };

  // Failed is the offer a stopped instance made.
  struct Failed {};

  // Due is a request the next frame carries out, and Held one that waits for
  // the running instance to release its hold.
  struct Due {};

  struct Held {};

  std::variant<None, Slowed, Failed, Due, Held> state_;
  Clock::time_point warned_at_;
};

}  // namespace modlock::wasm
