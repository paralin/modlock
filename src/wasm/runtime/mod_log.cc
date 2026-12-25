//go:build deps_only

#include "wasm/runtime/mod_log.h"

#include <algorithm>
#include <format>
#include <iostream>
#include <utility>

namespace modlock::wasm {
namespace {

// Clip returns text cut to ModLog::kLineBytes, with a note of what was cut. It
// cuts before a whole UTF-8 character, since observers send the text on as a
// protobuf string.
std::string Clip(std::string_view text) {
  if (text.size() <= ModLog::kLineBytes) {
    return std::string(text);
  }
  size_t end = ModLog::kLineBytes;
  while (end > 0 && (static_cast<unsigned char>(text[end]) & 0xc0) == 0x80) {
    --end;
  }
  return std::format("{} [{} more bytes left out]", text.substr(0, end), text.size() - end);
}

}  // namespace

LogBudget::Outcome LogBudget::Spend(double cost, Clock::time_point now) {
  // Earn the time since the last text.
  const std::chrono::duration<double, std::ratio<60>> minutes = now - earned_;
  left_ = std::min(burst_, left_ + minutes.count() * per_minute_);
  earned_ = now;

  // A paused writer waits for a minute's worth, and for the text's cost.
  if (left_ < cost || (paused_ && left_ < per_minute_)) {
    ++left_out_;
    return std::exchange(paused_, true) ? Outcome::kLeftOut : Outcome::kPaused;
  }
  left_ -= cost;
  return std::exchange(paused_, false) ? Outcome::kResumed : Outcome::kKept;
}

uint64_t LogBudget::TakeLeftOut() {
  return std::exchange(left_out_, 0);
}

void LogBudget::Renew() {
  left_ = burst_;
  paused_ = false;
  left_out_ = 0;
}

std::optional<std::string> ModLog::Line(std::string_view name, std::string_view text) {
  auto line = Clip(text);
  std::lock_guard lock(mu_);
  if (!Admit(lines_, name, line)) {
    return std::nullopt;
  }
  std::cerr << std::format("[{}] {}\n", name, line);
  return line;
}

std::string ModLog::Failure(std::string_view name, std::string_view text) {
  auto line = Clip(text);
  std::lock_guard lock(mu_);
  if (Admit(failures_, name, line)) {
    std::cerr << std::format("[{}] {}\n", name, line);
  }
  return line;
}

void ModLog::Print(std::string_view name, std::ostream& out, std::string_view bytes) {
  std::lock_guard lock(mu_);
  if (Admit(lines_, name, bytes)) {
    out << bytes << std::flush;
  }
}

void ModLog::Renew() {
  std::lock_guard lock(mu_);
  lines_.Renew();
  failures_.Renew();
}

bool ModLog::Admit(LogBudget& budget, std::string_view name, std::string_view text) {
  // Charge the text, and each line in it as a line of its own.
  const auto lines = 1 + std::ranges::count(text, '\n');
  const auto cost =
      static_cast<double>(name.size() + text.size()) + kLineCost * static_cast<double>(lines);
  switch (budget.Spend(cost, LogBudget::Clock::now())) {
    case LogBudget::Outcome::kKept:
      return true;
    case LogBudget::Outcome::kResumed:
      std::cerr << std::format("[{}] {} log lines were left out\n", name, budget.TakeLeftOut());
      return true;
    case LogBudget::Outcome::kPaused:
      std::cerr << std::format(
          "[{}] logs more than the server keeps, so its lines are left out for a minute or more\n",
          name);
      return false;
    case LogBudget::Outcome::kLeftOut:
      return false;
  }
  return false;
}

}  // namespace modlock::wasm
