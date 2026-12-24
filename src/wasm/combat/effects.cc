//go:build deps_only

#include "wasm/combat/effects.h"

#include <algorithm>
#include <array>
#include <iostream>
#include <utility>

#include "modlock/gameinterop/connection_tracker.h"
#include "modlock/gameinterop/entity_abi.h"
#include "src/gameinterop/engine/hud.pb.h"
#include "try.h"
#include "wasm/core/services.h"
#include "wasm/core/values.h"

namespace modlock::wasm {

namespace {

// ScreenState returns the game's state for a screen effect.
Result<gameinterop::engine::ScreenEffectState> ScreenState(effects::ScreenEffect effect) {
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

Result<> Effects::ServerCommand(const ServerCommandRequest& request) {
  return console_.Run(request.command());
}

Result<> Effects::Chat(const effects::ChatRequest& request) {
  MODLOCK_TRY(messages, services_.messages());
  return (*messages)->Chat(request.player(), request.text());
}

Result<> Effects::CenterText(const effects::CenterTextRequest& request) {
  MODLOCK_TRY(messages, services_.messages());
  return (*messages)->CenterText(request.player(), request.text());
}

Result<> Effects::Announce(const effects::AnnounceRequest& request) {
  MODLOCK_TRY(messages, services_.messages());
  return (*messages)->Announce(request.player(), request.title(), request.text());
}

Result<combat::TraceResult> Effects::Trace(const combat::TraceOptions& request) {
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

Result<> Effects::Heal(const players::HealRequest& request) {
  // Read the live hero.
  MODLOCK_TRY(sample, players_.Live(request.player()));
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

Result<> Effects::ScreenEffect(const effects::ScreenEffectRequest& request) {
  // Resolve the messages, the screen's owner and the effect.
  MODLOCK_TRY(messages, services_.messages());
  MODLOCK_TRY(owner, ScreenOwner(request.player()));
  MODLOCK_TRY(state, ScreenState(request.effect()));

  // Show the effect with its timing.
  const auto& timing = request.timing();
  return (*messages)->ScreenEffect(request.player(), *owner, *state,
                                   {.delay = timing.delay(),
                                    .fade_in = timing.fade_in(),
                                    .hold = timing.hold(),
                                    .fade_out = timing.fade_out()});
}

Result<> Effects::ClearScreenEffect(const effects::ClearScreenEffectRequest& request) {
  // Resolve the messages, the screen's owner and the effect.
  MODLOCK_TRY(messages, services_.messages());
  MODLOCK_TRY(owner, ScreenOwner(request.player()));
  MODLOCK_TRY(state, ScreenState(request.effect()));
  return (*messages)->ClearScreenEffect(request.player(), *owner, *state);
}

Result<int32_t> Effects::ScreenOwner(int32_t slot) {
  // The client drops an effect unless its owner is a live entity, so the
  // effect belongs to the player's hero.
  MODLOCK_TRY(sample, players_.Live(slot));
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

Result<effects::SoundResponse> Effects::PlaySound(const std::string& sound, int32_t source,
                                                  const effects::SoundOptions& options) {
  MODLOCK_TRY(messages, services_.messages());

  // Send to the listed players, or to every player, skipping any slot that
  // holds no player to hear it.
  const uint64_t humans = HumanSlots();
  uint64_t recipients = options.listeners().empty() ? humans : 0;
  for (const auto slot : options.listeners()) {
    if (gameinterop::IsPlayerSlot(slot)) {
      recipients |= humans & uint64_t{1} << slot;
    }
  }

  MODLOCK_TRY(id, (*messages)->StartSound(
                      recipients, sound, source,
                      {options.has_volume() ? std::optional(options.volume()) : std::nullopt,
                       options.has_pitch() ? std::optional(options.pitch()) : std::nullopt}));
  effects::SoundResponse response;
  response.set_id(*id);
  return response;
}

Result<effects::SoundResponse> Effects::Sound(const effects::SoundRequest& request) {
  // Play the sound on the live player's hero, which it follows.
  MODLOCK_TRY(hero, ScreenOwner(request.player()));
  return PlaySound(request.sound(), *hero, request.options());
}

Result<effects::SoundResponse> Effects::EmitSound(const effects::EmitSoundRequest& request) {
  // Play the sound on the live entity, which it follows.
  MODLOCK_CHECK(LiveEntity(request.entity()));
  const auto index = static_cast<int32_t>(gameinterop::EntityIndexOf(request.entity()));
  return PlaySound(request.sound(), index, request.options());
}

Result<> Effects::AdjustSound(const effects::AdjustSoundRequest& request) {
  // Every player gets the change; one not playing the sound ignores it.
  MODLOCK_TRY(messages, services_.messages());
  return (*messages)->SetSoundFields(
      HumanSlots(), request.id(),
      {request.has_volume() ? std::optional(request.volume()) : std::nullopt,
       request.has_pitch() ? std::optional(request.pitch()) : std::nullopt});
}

Result<> Effects::StopSound(const effects::StopSoundRequest& request) {
  // Every player gets the stop; one not playing the sound ignores it.
  MODLOCK_TRY(messages, services_.messages());
  return (*messages)->StopSound(HumanSlots(), request.id());
}

}  // namespace modlock::wasm
