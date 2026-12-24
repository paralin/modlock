//go:build deps_only

#include "wasm/plugin/skipped_frames.h"

#include <format>
#include <utility>

#include "wasm/runtime/instance.h"

namespace modlock::wasm {
namespace {

// Hottest describes the stack with the most samples for the log line that
// reports a slow frame, such as "; hottest hotLoop (mod.js:5), 8 of 9 samples".
// It returns nothing when the frame took no sample.
std::string Hottest(const profile::StackSamples& samples) {
  // A frame without a sampled leaf has nothing to attribute.
  if (samples.stacks().empty() || samples.stacks(0).frames().empty()) {
    return {};
  }
  const auto& stack = samples.stacks(0);
  const auto& leaf = stack.frames(0);
  std::string text =
      std::format("; hottest {}", leaf.function().empty() ? "<anonymous>" : leaf.function());
  if (!leaf.file().empty()) {
    text += std::format(" ({}", leaf.file());
    if (leaf.line() > 0) {
      text += std::format(":{}", leaf.line());
    }
    text += ')';
  }
  return text + std::format(", {} of {} samples", stack.samples(), samples.total());
}

}  // namespace

void SkippedFrames::Due(bool skipped) {
  ++due_;
  if (skipped) {
    ++skipped_;
  }
}

void SkippedFrames::Ran(Clock::duration spent, const Instance* instance) {
  if (spent <= slowest_ || !instance) {
    return;
  }
  slowest_ = spent;
  slowest_text_ = instance->Report();
  slowest_frame_ = instance->Describe();
}

std::optional<SkippedFrames::Report> SkippedFrames::Take(Clock::time_point now) {
  if (skipped_ == 0 || now - reported_ < kReportPeriod) {
    return std::nullopt;
  }
  Report report{
      .text = std::format("skipped {} of {} frames to repay slow ones; the slowest took "
                          "{} ms: {}{}",
                          skipped_, due_,
                          std::chrono::duration_cast<std::chrono::milliseconds>(slowest_).count(),
                          slowest_text_, Hottest(slowest_frame_.samples())),
      .slowest = std::move(slowest_frame_)};
  report.slowest.set_skipped(skipped_);
  report.slowest.set_frames(due_);

  // Count afresh.
  *this = {};
  reported_ = now;
  return report;
}

}  // namespace modlock::wasm
