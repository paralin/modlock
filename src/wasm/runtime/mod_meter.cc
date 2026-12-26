#include "wasm/runtime/mod_meter.h"

#include <algorithm>
#include <format>
#include <iostream>
#include <utility>

namespace modlock::wasm {

namespace {

// kPeriod is how often each measurement is reported.
constexpr auto kPeriod = std::chrono::minutes(1);

// Hottest describes the stack with the most samples for the log line that
// reports a slow frame, such as "; hottest hotLoop (mod.js:5), 8 of 9 samples".
// It returns nothing when the frame took no sample.
std::string Hottest(const profile::StackSamples& samples) {
  if (samples.stacks().empty() || samples.stacks(0).frames().empty()) {
    return {};
  }
  const auto& stack = samples.stacks(0);
  const auto& leaf = stack.frames(0);
  std::string text = "; hottest " + (leaf.function().empty() ? "<anonymous>" : leaf.function());
  if (!leaf.file().empty()) {
    text += " (" + leaf.file() + (leaf.line() > 0 ? std::format(":{}", leaf.line()) : "") + ")";
  }
  return text + std::format(", {} of {} samples", stack.samples(), samples.total());
}

// Milliseconds returns duration as a fractional count.
double Milliseconds(ModMeter::Clock::duration duration) {
  return std::chrono::duration<double, std::milli>(duration).count();
}

}  // namespace

void ModMeter::Section::Add(Clock::time_point began) {
  const auto spent = Clock::now() - began;
  ++frames;
  total += spent;
  slowest = std::max(slowest, spent);
}

bool ModMeter::Due(Clock::time_point now) {
  ++paced_;
  const bool due = pacer_.Due(now);
  skipped_ += due ? 0 : 1;
  return due;
}

void ModMeter::Ran(Clock::time_point began) {
  // The slowest frame keeps its processor time report, since time the engine
  // thread spent waiting, as on a page fault or a lock, is in the frame but
  // not in its report.
  const auto ended = Clock::now();
  const auto spent = ended - began;
  if (spent > slowest_ && mod_.instance) {
    slowest_ = spent;
    slowest_report_ = mod_.instance->Report();
    slowest_frame_ = mod_.instance->Describe();
  }
  pacer_.Ran(spent, mod_.instance ? mod_.instance->ProcessorTime() : spent);
  if (skipped_ == 0 || ended - shed_logged_ < kPeriod) {
    return;
  }

  // Report the count and the slowest frame, then count afresh.
  slowest_frame_.set_skipped(skipped_);
  slowest_frame_.set_frames(paced_);
  mod_.Log(std::format("skipped {} of {} frames to repay slow ones; the slowest took {} ms: {}{}",
                       std::exchange(skipped_, 0), std::exchange(paced_, 0),
                       std::chrono::duration_cast<std::chrono::milliseconds>(slowest_).count(),
                       slowest_report_, Hottest(slowest_frame_.samples())));
  mod_.Tell(&WasmHostObserver::SlowFrame, slowest_frame_);
  slowest_frame_.Clear();
  slowest_ = {};
  shed_logged_ = ended;
}

void ModMeter::Count(const Call& call, const Reply& reply, bool refused, Clock::time_point began) {
  const auto elapsed =
      std::chrono::duration_cast<std::chrono::microseconds>(Clock::now() - began).count();
  calls_.Count(call, reply, refused, static_cast<uint64_t>(std::max<int64_t>(elapsed, 0)));
}

bool ModMeter::ReportDue() const {
  return Clock::now() - reported_ >= kPeriod;
}

void ModMeter::Report() {
  reported_ = Clock::now();
  if (const auto calls = calls_.Take()) {
    mod_.Tell(&WasmHostObserver::Called, *calls);
  }
  if (play.frames > 0) {
    const auto mean = [](const Section& section) {
      return section.frames == 0 ? 0.0 : Milliseconds(section.total) / section.frames;
    };
    std::cerr << std::format(
        "[{}] host frame work: play {} frames mean {:.2f} max {:.2f} ms, observe {} frames mean "
        "{:.2f} max {:.2f} ms\n",
        mod_.name, play.frames, mean(play), Milliseconds(play.slowest), observe.frames,
        mean(observe), Milliseconds(observe.slowest));
  }
  play = {};
  observe = {};
}

}  // namespace modlock::wasm
