//go:build deps_only

#include "wasm/effects/effects.h"

#include <algorithm>
#include <array>
#include <cmath>
#include <format>
#include <iostream>
#include <optional>
#include <utility>
#include <variant>
#include <vector>

#include "modlock/gameinterop/connection_tracker.h"
#include "modlock/gameinterop/entity_abi.h"
#include "src/gameinterop/engine/hud.pb.h"
#include "wasm/game/game.h"
#include "wasm/game/game_internal.h"

namespace modlock::wasm {

namespace {

// ScreenState returns the game's state for a screen effect.
std::expected<gameinterop::engine::ScreenEffectState, std::string> ScreenState(
    effects::ScreenEffect effect) {
  switch (effect) {
    case effects::SCREEN_EFFECT_KILLED:
      return gameinterop::engine::SCREEN_EFFECT_STATE_KILLED;
    case effects::SCREEN_EFFECT_BLACK:
      return gameinterop::engine::SCREEN_EFFECT_STATE_BLACK;
    case effects::SCREEN_EFFECT_BLINDED:
      return gameinterop::engine::SCREEN_EFFECT_STATE_BLINDED;
    case effects::SCREEN_EFFECT_DARKNESS:
      return gameinterop::engine::SCREEN_EFFECT_STATE_DRIFTER_DARKNESS_CASTER;
    case effects::SCREEN_EFFECT_MATCH_INTRO:
      return gameinterop::engine::SCREEN_EFFECT_STATE_MATCH_INTRO;
    default:
      return std::unexpected("the screen effect is unknown");
  }
}

using SoundField = gameinterop::NativeUserMessages::SoundField;

// SoundFields returns a sound's scales and the fields a mod set, in the order
// the client applies them. The stock stacks multiply volume_mult and
// pitch_adjust into the event's own level and pitch, and no event sets them,
// so 1 leaves the sound as authored. The fields volume and pitch replace the
// authored values, and volume is in decibels.
std::expected<std::vector<SoundField>, std::string> SoundFields(
    std::optional<float> volume, std::optional<float> pitch,
    const google::protobuf::RepeatedPtrField<effects::SoundField>& fields) {
  std::vector<SoundField> packed;
  if (volume) {
    packed.push_back({"volume_mult", *volume});
  }
  if (pitch) {
    packed.push_back({"pitch_adjust", *pitch});
  }
  for (const auto& field : fields) {
    const auto& value = field.value();
    switch (value.value_case()) {
      case effects::SoundValue::kFlag:
        packed.push_back({field.name(), value.flag()});
        break;
      case effects::SoundValue::kNumber:
        packed.push_back({field.name(), value.number()});
        break;
      case effects::SoundValue::kName:
        packed.push_back({field.name(), value.name()});
        break;
      case effects::SoundValue::kPosition:
        packed.push_back({field.name(), std::array{static_cast<float>(value.position().x()),
                                                   static_cast<float>(value.position().y()),
                                                   static_cast<float>(value.position().z())}});
        break;
      case effects::SoundValue::VALUE_NOT_SET:
        return std::unexpected("the sound field " + field.name() + " has no value");
    }
  }

  // A sound at an endless level or place would reach the player's mixer.
  const auto finite = [](const SoundField& field) {
    if (const auto* number = std::get_if<float>(&field.value)) {
      return std::isfinite(*number);
    }
    const auto* position = std::get_if<std::array<float, 3>>(&field.value);
    return !position || std::ranges::all_of(*position, [](float v) { return std::isfinite(v); });
  };
  if (const auto bad = std::ranges::find_if_not(packed, finite); bad != packed.end()) {
    return std::unexpected("the sound field " + bad->name + " is not a finite number");
  }
  return packed;
}

}  // namespace

Effects::Effects(GameServices& services, EngineHost* engine, Roster& players,
                 std::function<std::string()> mod)
    : services_(services), engine_(engine), players_(players), mod_(std::move(mod)) {}

std::expected<void, std::string> Effects::ServerCommand(const ServerCommandRequest& request) {
  return services_.ServerCommand(mod_(), request.command());
}

std::expected<void, std::string> Effects::Chat(const effects::ChatRequest& request) {
  auto messages = services_.Messages();
  if (!messages) {
    return std::unexpected(messages.error());
  }
  return (*messages)->Chat(request.player(), request.text());
}

std::expected<void, std::string> Effects::CenterText(const effects::CenterTextRequest& request) {
  auto messages = services_.Messages();
  if (!messages) {
    return std::unexpected(messages.error());
  }
  return (*messages)->CenterText(request.player(), request.text());
}

std::expected<void, std::string> Effects::Announce(const effects::AnnounceRequest& request) {
  auto messages = services_.Messages();
  if (!messages) {
    return std::unexpected(messages.error());
  }
  return (*messages)->Announce(request.player(), request.title(), request.text());
}

std::expected<combat::TraceResult, std::string> Effects::Trace(
    const combat::TraceOptions& request) {
  // Refuse options the game's trace cannot honor.
  gameinterop::TraceOptions options;
  if (request.ignore_size() > static_cast<int>(options.ignored_entities.size())) {
    return std::unexpected("a trace ignores at most two entities");
  }

  // Resolve the world's collision.
  auto trace = engine_->Trace();
  if (!trace) {
    return Unavailable(trace.error());
  }
  if (!(*trace)->IsReady()) {
    return Unavailable("the world's collision is not ready");
  }

  // Set the layers to hit and to exclude, and the entities to pass through.
  if (request.layers() != 0) {
    options.interacts_with = request.layers();
  }
  options.interacts_exclude = request.exclude();
  std::ranges::copy(request.ignore(), options.ignored_entities.begin());

  // Trace the line.
  auto result = (*trace)->Query(Floats(request.start()), Floats(request.end()),
                                gameinterop::TraceLine{}, options);
  if (!result) {
    return Unavailable(result.error());
  }
  unavailable_.clear();

  // Report the hit or the miss.
  combat::TraceResult response;
  if (!result->DidHit()) {
    response.mutable_miss();
    return response;
  }
  auto* hit = response.mutable_hit();
  SetVector(hit->mutable_position(), result->position);
  SetVector(hit->mutable_normal(), result->normal);
  hit->set_start_solid(result->start_in_solid);
  hit->set_entity(HitEntity(result->entity_handle));
  return response;
}

combat::TraceResult Effects::Unavailable(std::string reason) {
  if (reason != unavailable_) {
    std::cerr << "traces are unavailable: " << reason << '\n';
    unavailable_ = reason;
  }
  combat::TraceResult response;
  response.mutable_unavailable()->set_reason(std::move(reason));
  return response;
}

std::expected<void, std::string> Effects::Heal(const players::HealRequest& request) {
  // Read the live hero.
  auto sample = players_.Live(request.player());
  if (!sample) {
    return std::unexpected(sample.error());
  }
  if (sample->health <= 0) {
    return std::unexpected("the player's hero is dead");
  }

  // Raise its health, at most to its maximum.
  // Sum in 64 bits, so an amount near the int32 limit heals to full.
  const int64_t maximum = sample->effective_max_health.value_or(sample->max_health);
  const auto health =
      static_cast<int32_t>(std::min(maximum, int64_t{sample->health} + int64_t{request.amount()}));
  if (health <= sample->health) {
    return {};
  }
  if (!gameinterop::RestorePawnHealth(sample->pawn, health, sample->max_health)) {
    return std::unexpected("cannot heal the player's hero");
  }
  return {};
}

std::expected<void, std::string> Effects::ScreenEffect(
    const effects::ScreenEffectRequest& request) {
  auto screen = ResolveScreen(request.player(), request.effect());
  if (!screen) {
    return std::unexpected(screen.error());
  }

  // Show the effect with its timing.
  const auto& timing = request.timing();
  return screen->messages->ScreenEffect(request.player(), screen->owner, screen->state,
                                        {.delay = timing.delay(),
                                         .fade_in = timing.fade_in(),
                                         .hold = timing.hold(),
                                         .fade_out = timing.fade_out()});
}

std::expected<void, std::string> Effects::ClearScreenEffect(
    const effects::ClearScreenEffectRequest& request) {
  auto screen = ResolveScreen(request.player(), request.effect());
  if (!screen) {
    return std::unexpected(screen.error());
  }
  return screen->messages->ClearScreenEffect(request.player(), screen->owner, screen->state);
}

std::expected<Effects::Screen, std::string> Effects::ResolveScreen(int32_t slot,
                                                                   effects::ScreenEffect effect) {
  auto messages = services_.Messages();
  if (!messages) {
    return std::unexpected(messages.error());
  }
  auto owner = ScreenOwner(slot);
  if (!owner) {
    return std::unexpected(owner.error());
  }
  auto state = ScreenState(effect);
  if (!state) {
    return std::unexpected(state.error());
  }
  return Screen{.messages = *messages, .owner = *owner, .state = *state};
}

std::expected<int32_t, std::string> Effects::ScreenOwner(int32_t slot) {
  // The client drops an effect unless its owner is a live entity, so the
  // effect belongs to the player's hero.
  auto sample = players_.Live(slot);
  if (!sample) {
    return std::unexpected(sample.error());
  }
  return static_cast<int32_t>(gameinterop::EntityIndexOf(sample->pawn_handle));
}

uint64_t Effects::HumanSlots() {
  uint64_t slots = 0;
  for (int32_t slot = 0; slot < gameinterop::kMaxPlayerSlots; ++slot) {
    const auto state = gameinterop::ConnectionTracker::StateForSlot(slot);
    if (state.occupied && !state.is_bot) {
      slots |= uint64_t{1} << slot;
    }
  }
  return slots;
}

void Effects::CheckSound(const std::string& sound) {
  // A mod that makes up names without end logs only the first ones.
  constexpr size_t kMaxUnknownSounds = 100;
  if (services_.HasSound(sound) || unknown_sounds_.size() == kMaxUnknownSounds ||
      !unknown_sounds_.insert(sound).second) {
    return;
  }
  services_.Report(
      mod_(),
      std::format("the game has no sound event {}; only a player whose content adds it hears it",
                  sound));
}

std::expected<effects::SoundResponse, std::string> Effects::PlaySound(
    const std::string& sound, int32_t source, const effects::SoundOptions& options) {
  // Name an unknown sound, which still goes out: a player's content may add it.
  CheckSound(sound);
  auto messages = services_.Messages();
  if (!messages) {
    return std::unexpected(messages.error());
  }

  // Send to the listed players, or to every player, skipping any slot that
  // holds no player to hear it.
  const uint64_t humans = HumanSlots();
  uint64_t recipients = options.listeners().empty() ? humans : 0;
  for (const auto slot : options.listeners()) {
    if (gameinterop::IsPlayerSlot(slot)) {
      recipients |= humans & uint64_t{1} << slot;
    }
  }

  // Collect the sound's fields; an entity field holds the entity's index.
  auto fields = SoundFields(options.has_volume() ? std::optional(options.volume()) : std::nullopt,
                            options.has_pitch() ? std::optional(options.pitch()) : std::nullopt,
                            options.fields());
  if (!fields) {
    return std::unexpected(fields.error());
  }
  for (const auto& field : options.entities()) {
    if (auto entity = LiveEntity(field.entity()); !entity) {
      return std::unexpected(entity.error());
    }
    fields->push_back(
        {field.name(), static_cast<float>(gameinterop::EntityIndexOf(field.entity()))});
  }

  auto id = (*messages)->StartSound(recipients, sound, source, *fields);
  if (!id) {
    return std::unexpected(id.error());
  }
  effects::SoundResponse response;
  response.set_id(*id);
  return response;
}

std::expected<effects::SoundResponse, std::string> Effects::Sound(
    const effects::SoundRequest& request) {
  // Play the sound on the live player's hero, which it follows.
  auto hero = ScreenOwner(request.player());
  if (!hero) {
    return std::unexpected(hero.error());
  }
  return PlaySound(request.sound(), *hero, request.options());
}

std::expected<effects::SoundResponse, std::string> Effects::EmitSound(
    const effects::EmitSoundRequest& request) {
  // Play the sound on the live entity, which it follows.
  if (auto entity = LiveEntity(request.entity()); !entity) {
    return std::unexpected(entity.error());
  }
  const auto index = static_cast<int32_t>(gameinterop::EntityIndexOf(request.entity()));
  return PlaySound(request.sound(), index, request.options());
}

std::expected<void, std::string> Effects::AdjustSound(const effects::AdjustSoundRequest& request) {
  // Every player gets the change; one not playing the sound ignores it.
  auto messages = services_.Messages();
  if (!messages) {
    return std::unexpected(messages.error());
  }
  auto fields = SoundFields(request.has_volume() ? std::optional(request.volume()) : std::nullopt,
                            request.has_pitch() ? std::optional(request.pitch()) : std::nullopt,
                            request.fields());
  if (!fields) {
    return std::unexpected(fields.error());
  }
  return (*messages)->SetSoundFields(HumanSlots(), request.id(), *fields);
}

std::expected<void, std::string> Effects::StopSound(const effects::StopSoundRequest& request) {
  // Every player gets the stop; one not playing the sound ignores it.
  auto messages = services_.Messages();
  if (!messages) {
    return std::unexpected(messages.error());
  }
  return (*messages)->StopSound(HumanSlots(), request.id());
}

std::expected<void, std::string> Effects::StopSoundByName(
    const effects::StopSoundByNameRequest& request) {
  auto messages = services_.Messages();
  if (!messages) {
    return std::unexpected(messages.error());
  }
  const uint64_t humans = HumanSlots();
  uint64_t recipients = request.listeners().empty() ? humans : 0;
  for (const auto slot : request.listeners()) {
    if (gameinterop::IsPlayerSlot(slot)) {
      recipients |= humans & uint64_t{1} << slot;
    }
  }
  int32_t source = -1;
  if (request.has_entity()) {
    if (auto entity = LiveEntity(request.entity()); !entity) {
      return std::unexpected(entity.error());
    }
    source = static_cast<int32_t>(gameinterop::EntityIndexOf(request.entity()));
  }
  return (*messages)->StopSoundHash(recipients, request.sound(), source);
}

}  // namespace modlock::wasm
