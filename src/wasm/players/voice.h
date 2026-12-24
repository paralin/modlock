#pragma once

#include <cstdint>
#include <functional>
#include <map>
#include <optional>
#include <set>
#include <string>
#include <utility>

#include "modlock/gameinterop/voice_hook.h"
#include "src/wasm/effects/effects.pb.h"
#include "try.h"
#include "wasm/core/lifetime.h"
#include "wasm/core/module.h"
#include "wasm/core/services.h"
#include "wasm/core/sources.h"
#include "wasm/host_service.gen.h"
#include "wasm/players/roster.h"

namespace modlock::wasm {

class Voice;

// VoiceLines is the host-wide voice hook, which drops each voice line a mod
// silences.
class VoiceLines : public Sources<Voice> {
 public:
  explicit VoiceLines(GameServices& services) : services_(services) {}

  // Install installs the hook on first use.
  Result<> Install();

  // Concepts resolves the named voice concepts, caching each value. It
  // returns those it knows and, second, the names it does not.
  std::pair<std::set<int32_t>, std::string> Concepts(
      const google::protobuf::RepeatedPtrField<std::string>& names);

 private:
  // Speaks reports whether no mod silences concept_value for speaker.
  bool Speaks(void* speaker, int32_t concept_value) const;

  GameServices& services_;
  // concepts_ caches each concept name's value.
  std::map<std::string, int32_t, std::less<>> concepts_;
  std::optional<gameinterop::VoiceHook> hook_;
};

// Voice keeps heroes from speaking the voice concepts a mod silences, for
// every hero or one player's. The shared voice hook merges every mod's
// silences.
class Voice final : public Module, public VoiceCalls {
 public:
  // lines and players outlive the voice.
  Voice(VoiceLines& lines, Roster& players)
      : lines_(lines), players_(players), registered_(lines, this) {}

  // The calls replace the mod's silences.
  Result<> SilenceVoice(const effects::SilenceVoiceRequest& request) override;
  Result<> SilencePlayerVoice(const effects::SilencePlayerVoiceRequest& request) override;

  // Silences reports whether the mod silences concept_value for every hero.
  bool Silences(int32_t concept_value) const {
    return silenced_ && silenced_.Find()->contains(concept_value);
  }

  // SilencesSpeaker reports whether the mod silences concept_value for the
  // hero with the pawn handle speaker.
  bool SilencesSpeaker(uint32_t speaker, int32_t concept_value) const;

 private:
  // Silence installs the voice hook while the mod silences any concept, then
  // reports the concept names the game did not know, from unknown.
  Result<> Silence(const std::string& unknown);

  VoiceLines& lines_;
  Roster& players_;
  // silenced_ is the voice concepts the mod keeps every hero from speaking,
  // and silenced_players_ those it keeps from one player's hero. Neither is
  // held while empty, and both follow the mod into the next world.
  Single<std::set<int32_t>, WorldLife{.world_ending = kKeep, .clear = kDrop}> silenced_{*this};
  PerSlot<std::set<int32_t>, SlotLife{.leave = kDrop, .world_ending = kKeep, .clear = kDrop}>
      silenced_players_{*this};
  Registration<Voice> registered_;
};

}  // namespace modlock::wasm
