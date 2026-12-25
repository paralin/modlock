//go:build deps_only

#include "wasm/effects/effects.h"

#include <algorithm>
#include <array>
#include <iostream>
#include <utility>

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

std::expected<effects::SoundResponse, std::string> Effects::PlaySound(
    const std::string& sound, int32_t source, const effects::SoundOptions& options) {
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

  auto id = (*messages)->StartSound(
      recipients, sound, source,
      {options.has_volume() ? std::optional(options.volume()) : std::nullopt,
       options.has_pitch() ? std::optional(options.pitch()) : std::nullopt});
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
  return (*messages)->SetSoundFields(
      HumanSlots(), request.id(),
      {request.has_volume() ? std::optional(request.volume()) : std::nullopt,
       request.has_pitch() ? std::optional(request.pitch()) : std::nullopt});
}

std::expected<void, std::string> Effects::StopSound(const effects::StopSoundRequest& request) {
  // Every player gets the stop; one not playing the sound ignores it.
  auto messages = services_.Messages();
  if (!messages) {
    return std::unexpected(messages.error());
  }
  return (*messages)->StopSound(HumanSlots(), request.id());
}

}  // namespace modlock::wasm
