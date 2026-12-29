//go:build deps_only

#include "wasm/effects/voice.h"

#include <string>
#include <utility>

#include "wasm/game/game.h"

namespace modlock::wasm {

Voice::Voice(GameServices& services, Roster& players) : services_(services), players_(players) {
  services_.VoiceSources().Add(this);
}

Voice::~Voice() {
  services_.VoiceSources().Remove(this);
}

std::expected<void, std::string> Voice::SilenceVoice(const effects::SilenceVoiceRequest& request) {
  auto [concepts, unknown] = services_.Silenced(request.concepts());
  if (concepts.empty()) {
    silenced_.Forget();
  } else {
    silenced_.Hold(std::move(concepts));
  }
  return Silence(unknown);
}

std::expected<void, std::string> Voice::SilencePlayerVoice(
    const effects::SilencePlayerVoiceRequest& request) {
  auto [concepts, unknown] = services_.Silenced(request.concepts());
  if (concepts.empty()) {
    silenced_players_.Forget(request.player());
  } else {
    silenced_players_.Hold(request.player(), std::move(concepts));
  }
  return Silence(unknown);
}

std::expected<void, std::string> Voice::Silence(const std::string& unknown) {
  // The hook stays once installed; an empty silence costs it one lookup.
  if (silenced_ || !silenced_players_.Empty()) {
    if (auto voice = services_.Voice(); !voice) {
      return voice;
    }
  }
  if (!unknown.empty()) {
    return std::unexpected("unknown voice concepts: " + unknown);
  }
  return {};
}

bool Voice::Silences(int32_t concept_value) const {
  const auto* silenced = silenced_.Find();
  return silenced != nullptr && silenced->contains(concept_value);
}

bool Voice::SilencesSpeaker(uint32_t speaker, int32_t concept_value) const {
  if (silenced_players_.Empty()) {
    return false;
  }
  const auto slot = players_.Observer().SlotOfPawn(speaker);
  if (!slot) {
    return false;
  }
  const auto* found = silenced_players_.Find(*slot);
  return found != nullptr && found->contains(concept_value);
}

}  // namespace modlock::wasm
