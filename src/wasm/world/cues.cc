#include "wasm/world/cues.h"

#include <algorithm>
#include <utility>

#include "modlock/gameinterop/connection_tracker.h"
#include "modlock/gameinterop/entity_abi.h"
#include "try.h"

namespace modlock::wasm {

using gameinterop::NativeEffectFilter;

Result<> CueFilter::Install(EngineHost* engine) {
  if (filter_) {
    return {};
  }
  if (!engine) {
    return std::unexpected("cue rules need the engine host");
  }
  MODLOCK_TRY(posts, engine->Posts());
  MODLOCK_TRY(filter, NativeEffectFilter::Install(
                          **posts,
                          [this](NativeEffectFilter::Kind kind) {
                            return std::ranges::any_of(
                                *this, [&](const Cues* cues) { return cues->Names(kind); });
                          },
                          [this](const NativeEffectFilter::Cue& cue) {
                            uint64_t skipped = 0;
                            for (const auto* cues : *this) {
                              skipped |= cues->Skipped(cue);
                            }
                            return skipped;
                          }));
  filter_ = std::move(*filter);
  return {};
}

Result<> Cues::HideCues(const effects::HideCuesRequest& request) {
  Rules particles;
  Rules sounds;
  for (const auto& rule : request.rules()) {
    if (rule.has_sound() == rule.has_particle_id()) {
      return std::unexpected("a cue rule names one sound or one particle");
    }
    Rule kept{.source = rule.has_source()
                            ? static_cast<int32_t>(gameinterop::EntityIndexOf(rule.source()))
                            : -1};
    for (const auto slot : rule.viewers()) {
      if (!gameinterop::IsPlayerSlot(slot)) {
        return std::unexpected("cue viewer slot " + std::to_string(slot) + " is out of range");
      }
      kept.viewers |= uint64_t{1} << slot;
    }
    if (rule.viewers().empty()) {
      kept.viewers = ~uint64_t{0};
    }
    if (rule.has_sound()) {
      sounds[NativeEffectFilter::SoundName(rule.sound())].push_back(kept);
    } else {
      particles[rule.particle_id()].push_back(kept);
    }
  }

  // The filter stays once installed; with no rules it forwards each cue
  // message unread.
  if (!particles.empty() || !sounds.empty()) {
    MODLOCK_CHECK(filter_.Install(engine_));
  }
  particles_ = std::move(particles);
  sounds_ = std::move(sounds);
  return {};
}

void Cues::AfterLeave(int32_t slot) {
  // A rule's viewers are the players in those slots now; the next player
  // there starts clear.
  for (auto* rules : {&particles_, &sounds_}) {
    for (auto& [name, kept] : *rules) {
      for (auto& rule : kept) {
        rule.viewers &= ~(uint64_t{1} << slot);
      }
    }
  }
}

void Cues::AfterClear() {
  particles_.clear();
  sounds_.clear();
}

uint64_t Cues::Skipped(const NativeEffectFilter::Cue& cue) const {
  const auto& rules = Of(cue.kind);
  const auto found = rules.find(cue.name);
  if (found == rules.end()) {
    return 0;
  }
  uint64_t skipped = 0;
  for (const auto& rule : found->second) {
    if (rule.source < 0 || rule.source == cue.source) {
      skipped |= rule.viewers;
    }
  }
  return skipped;
}

}  // namespace modlock::wasm
