#pragma once

#include <chrono>
#include <cstdint>
#include <iosfwd>
#include <mutex>
#include <optional>
#include <string>
#include <string_view>

namespace modlock::wasm {

// LogBudget bounds what a writer adds to a log over time. It starts with
// burst bytes and earns per_minute more each minute, up to burst. A writer
// that spends it all is paused until a minute's worth is earned back, so the
// pause and its end are two notices a minute at most, not one for each line.
class LogBudget {
 public:
  using Clock = std::chrono::steady_clock;

  // Outcome says what becomes of one text. Paused is the first one left out
  // and Resumed the first one kept again.
  enum class Outcome { kKept, kResumed, kPaused, kLeftOut };

  LogBudget(double burst, double per_minute)
      : burst_(burst), per_minute_(per_minute), left_(burst) {}

  // Spend takes cost bytes at now, or counts the text as left out.
  Outcome Spend(double cost, Clock::time_point now);

  // TakeLeftOut returns how many texts were left out since it was last asked.
  uint64_t TakeLeftOut();

  // Renew fills the budget and ends a pause.
  void Renew();

 private:
  const double burst_;
  const double per_minute_;
  double left_;
  Clock::time_point earned_{};
  bool paused_ = false;
  uint64_t left_out_ = 0;
};

// ModLog writes what one mod's build logs to the server's standard output and
// error. All of the build's instances and workers share it, and it outlives
// them, so a mod that logs without end, or whose instances come and go, adds a
// bounded amount to a log other games on the machine share. When a text is
// left out, one line says so, and another says how many once lines are kept
// again.
//
// The lines that say why a mod stopped have a budget of their own, so a mod
// that spent its budget still leaves the reason in the log.
//
// Its methods may run on any thread, and hold a lock while they write, so a
// line stays whole.
class ModLog {
 public:
  // kLineBytes is the longest text one line keeps.
  static constexpr size_t kLineBytes = 16 * 1024;

  // kBurst and kPerMinute bound what a mod logs. The burst holds about ten
  // minutes of a line on every frame, which a mod author may write while they
  // look for a mistake.
  static constexpr double kBurst = 4 << 20;
  static constexpr double kPerMinute = 64 << 10;

  // kLineCost is what each line costs beside its bytes, since a reader of the
  // log adds a time and a source to every line.
  static constexpr double kLineCost = 64;

  // Line writes text under name, and returns the text it kept, cut to
  // kLineBytes, or nullopt when it left the text out.
  std::optional<std::string> Line(std::string_view name, std::string_view text);

  // Failure writes why name stopped, and returns that text cut to kLineBytes
  // whether or not the log kept it.
  std::string Failure(std::string_view name, std::string_view text);

  // Print writes to out the bytes a mod printed, as it printed them, or leaves
  // all of them out. name is for the notices alone.
  void Print(std::string_view name, std::ostream& out, std::string_view bytes);

  // Renew gives the mod its whole budget again, as for a new build.
  void Renew();

 private:
  // Admit spends the budget for text and writes the notices, and reports
  // whether to write text. The caller holds mu_.
  static bool Admit(LogBudget& budget, std::string_view name, std::string_view text);

  std::mutex mu_;
  LogBudget lines_{kBurst, kPerMinute};
  LogBudget failures_{kBurst / 16, kPerMinute / 16};
};

}  // namespace modlock::wasm
