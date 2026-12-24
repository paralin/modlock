//go:build deps_only

#include "wasm/players/voice.h"

#include <algorithm>
#include <iostream>

#include "try.h"
#include "wasm/core/values.h"

namespace modlock::wasm {

std::pair<std::set<int32_t>, std::string> VoiceLines::Concepts(
    const google::protobuf::RepeatedPtrField<std::string>& names) {
  std::set<int32_t> known;
  std::string unknown;
  for (const auto& name : names) {
    // Resolve each name in the server's enumerators.
    auto value = Cached(concepts_, name, [&] {
      return services_.image().and_then(
          [&](auto* image) { return gameinterop::VoiceConcept(*image, name); });
    });
    if (value) {
      known.insert(*value);
      continue;
    }
    std::cerr << "mod voice: " << value.error() << '\n';
    unknown += unknown.empty() ? name : ", " + name;
  }
  return {std::move(known), std::move(unknown)};
}

Result<> VoiceLines::Install() {
  if (!hook_) {
    MODLOCK_TRY(image, services_.image());
    MODLOCK_TRY(hook, gameinterop::VoiceHook::Install(**image,
                                                      [this](void* speaker, int32_t concept_value) {
                                                        return Speaks(speaker, concept_value);
                                                      }));
    hook_ = std::move(*hook);
  }
  return {};
}

bool VoiceLines::Speaks(void* speaker, int32_t concept_value) const {
  // A concept silenced for everyone needs no speaker.
  if (std::ranges::any_of(*this,
                          [&](const Voice* voice) { return voice->Silences(concept_value); })) {
    return false;
  }

  // Otherwise ask each mod about the player whose hero speaks.
  const auto handle = gameinterop::ReferenceHandleOf(speaker);
  return !handle || std::ranges::none_of(*this, [&](const Voice* voice) {
    return voice->SilencesSpeaker(*handle, concept_value);
  });
}

void Voice::Leave(int32_t slot) {
  silenced_players_.erase(slot);
}

void Voice::Clear() {
  silenced_.clear();
  silenced_players_.clear();
}

Result<> Voice::SilenceVoice(const effects::SilenceVoiceRequest& request) {
  auto [concepts, unknown] = lines_.Concepts(request.concepts());
  silenced_ = std::move(concepts);
  return Silence(unknown);
}

Result<> Voice::SilencePlayerVoice(const effects::SilencePlayerVoiceRequest& request) {
  auto [concepts, unknown] = lines_.Concepts(request.concepts());
  if (concepts.empty()) {
    silenced_players_.erase(request.player());
  } else {
    silenced_players_[request.player()] = std::move(concepts);
  }
  return Silence(unknown);
}

Result<> Voice::Silence(const std::string& unknown) {
  // The hook stays once installed; an empty silence costs it one lookup.
  if (!silenced_.empty() || !silenced_players_.empty()) {
    MODLOCK_CHECK(lines_.Install());
  }
  if (!unknown.empty()) {
    return std::unexpected("unknown voice concepts: " + unknown);
  }
  return {};
}

bool Voice::SilencesSpeaker(uint32_t speaker, int32_t concept_value) const {
  const auto slot = silenced_players_.empty() ? std::nullopt : players_.SlotOfPawn(speaker);
  if (!slot) {
    return false;
  }
  const auto found = silenced_players_.find(*slot);
  return found != silenced_players_.end() && found->second.contains(concept_value);
}

}  // namespace modlock::wasm
