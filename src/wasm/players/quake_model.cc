//go:build deps_only

#include "wasm/players/quake_model.h"

#include <utility>
#include <vector>

#include "modlock/gameinterop/entity_abi.h"

namespace modlock::wasm {

void QuakeModel::WorldReady() {
  floor_known_ = false;
  const auto& movement = mod_.build.manifest.movement();
  if (model_ || !mod_.instance || movement.model() != Movement::MODEL_QUAKEWORLD) {
    return;
  }

  // Build the model, and step the commands of each hero the mod serves
  // through it.
  auto model = quake::PlayerMovement::Create(mod_.build.collision, movement.scale());
  if (!model) {
    mod_.Log("movement is unavailable: " + model.error());
    return;
  }
  model_ = std::move(*model);
  auto stepping = mod_.host.game.steps.StepWith(
      this, mod_.name, [this](int32_t slot) { return mod_.scope.Serves(slot); },
      [this](gameinterop::MovementCall& call) {
        // The hook does not replicate the step, so a changed ground goes out
        // here.
        const auto ground = call.ground_entity;
        const bool stepped = model_->Step(call);
        if (stepped && call.ground_entity != ground) {
          static_cast<void>(gameinterop::NotifyEntityStateChanged(call.pawn));
        }
        return stepped;
      });
  if (!stepping) {
    mod_.Log("movement is unavailable: " + stepping.error());
    model_.reset();
  }
}

void QuakeModel::Frame() {
  if (!model_) {
    return;
  }
  for (const auto& landing : model_->TakeLandings()) {
    // Find the player who landed and what they landed on.
    const auto player = slots_.find(landing.player);
    if (player == slots_.end()) {
      continue;
    }
    const auto on = landing.on == 0 ? slots_.end() : slots_.find(landing.on);

    // Tell the mod, which may stop movement.
    movement::LandedEvent event;
    event.set_player(player->second);
    event.set_on(on == slots_.end() ? -1 : on->second);
    event.set_speed(landing.speed);
    static_cast<void>(mod_.events.Landed(event));
    if (!model_) {
      return;
    }
  }

  // Hand the model the current heroes.
  std::vector<quake::PlayerMovement::Player> players;
  slots_.clear();
  for (const auto& hero : game_.roster.Heroes()) {
    players.push_back({.pawn = hero.pawn, .handle = hero.handle, .feet = hero.feet});
    slots_.emplace(hero.handle, hero.slot);
  }
  model_->SetPlayers(std::move(players));
  FindFloor();
}

void QuakeModel::FindFloor() {
  // Heroes spawn in the air, so a trace down names the world entity they land
  // on before any has.
  if (floor_known_) {
    return;
  }
  auto trace = mod_.engine->Trace();
  if (!trace || !(*trace)->IsReady()) {
    return;
  }
  gameinterop::TraceOptions options;
  options.interacts_with = gameinterop::TraceMask(gameinterop::TraceLayer::kSolid);
  auto floor = (*trace)->Query({0, 0, 100}, {0, 0, -100}, gameinterop::TraceLine{}, options);
  if (floor && floor->entity_handle) {
    model_->SetWorld(*floor->entity_handle);
  }
  floor_known_ = true;
}

void QuakeModel::Stop() {
  if (model_) {
    static_cast<void>(mod_.host.game.steps.StepWith(this, {}, nullptr, nullptr));
  }
  model_.reset();
  slots_.clear();
}

}  // namespace modlock::wasm
