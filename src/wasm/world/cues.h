#pragma once

#include <cstdint>
#include <optional>
#include <string>
#include <unordered_map>
#include <vector>

#include "modlock/engine_host.h"
#include "modlock/gameinterop/native_effect_filter.h"
#include "src/wasm/effects/effects.pb.h"
#include "try.h"
#include "wasm/core/module.h"
#include "wasm/core/sources.h"
#include "wasm/host_service.gen.h"

namespace modlock::wasm {

class Cues;

// CueFilter is the host-wide effect filter, which keeps each particle and
// sound from the players a mod keeps it from.
class CueFilter : public Sources<Cues> {
 public:
  // Install installs the filter on engine's user message filter on first use.
  Result<> Install(EngineHost* engine);

 private:
  std::optional<gameinterop::NativeEffectFilter> filter_;
};

// Cues keeps the particles and sounds a mod names from the players it names,
// while the events that start them still resolve. The shared effect filter
// merges every mod's rules.
class Cues final : public Module, public CuesCalls {
 public:
  // filter and engine outlive the cues.
  Cues(CueFilter& filter, EngineHost* engine)
      : filter_(filter), engine_(engine), registered_(filter, this) {}

  // HideCues replaces the mod's rules.
  Result<> HideCues(const effects::HideCuesRequest& request) override;

  // AfterLeave lets the slot's next player see and hear every cue.
  void AfterLeave(int32_t slot) override;

  // AfterClear lets every player see and hear every cue.
  void AfterClear() override;

  // Names reports whether any of the mod's rules names a cue of kind.
  bool Names(gameinterop::NativeEffectFilter::Kind kind) const { return !Of(kind).empty(); }

  // Skipped returns the slots, one bit each, the mod keeps cue from.
  uint64_t Skipped(const gameinterop::NativeEffectFilter::Cue& cue) const;

 private:
  // Rule is one rule's source entity index, or -1 for any, and the slots it
  // keeps the cue from.
  struct Rule {
    int32_t source = -1;
    uint64_t viewers = 0;
  };

  using Rules = std::unordered_map<uint64_t, std::vector<Rule>>;

  const Rules& Of(gameinterop::NativeEffectFilter::Kind kind) const {
    return kind == gameinterop::NativeEffectFilter::Kind::kSound ? sounds_ : particles_;
  }

  CueFilter& filter_;
  EngineHost* engine_;
  // particles_ holds the rules by particle name and sounds_ by sound name
  // hash, so a cue costs one lookup.
  Rules particles_;
  Rules sounds_;
  Registration<Cues> registered_;
};

}  // namespace modlock::wasm
