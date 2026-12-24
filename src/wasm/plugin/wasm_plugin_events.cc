//go:build deps_only

#include <chrono>
#include <cstdint>
#include <expected>
#include <format>
#include <iostream>
#include <optional>
#include <string>
#include <utility>
#include <vector>

#include "modlock/gameinterop/entity_abi.h"
#include "wasm/plugin/wasm_plugin.h"

// How events reach a running mod, and those that no player or fight causes.
namespace modlock::wasm {

namespace {

// kLargeReply is the size in bytes past which a service reply's delivery is
// logged with the time it took.
constexpr size_t kLargeReply = 64 * 1024;

}  // namespace

std::expected<wasm::Reply, std::string> WasmPlugin::Send(const wasm::Call& call) {
  const Working working(*this);

  // Every event after Start sees the current players, which the report
  // before it carries; a nested event is refused, so it reports nothing. The
  // report's own events go without one.
  if (!sending_ && call.method() != "Start" && call.method() != "PlayersChanged" &&
      call.method() != "PlayerJoined" && call.method() != "PlayerLeft" &&
      call.method() != "PlayerAway" && call.method() != "PlayerReturned") {
    ReportPlayers();
  }
  if (!instance_) {
    return std::unexpected(name_ + " is not running");
  }

  // An event about a player the mod does not serve never reaches it.
  if (!scope_.Hears(call)) {
    return wasm::Reply();
  }
  const bool nested = std::exchange(sending_, true);
  auto reply = instance_->Deliver(call);
  sending_ = nested;
  if (!reply) {
    // A failed mod stops alone; a refused nested event leaves it running.
    if (instance_->Failure()) {
      Failed("stopped: " + reply.error());
      Halt();
      Stopped();
    }
    return reply;
  }

  // A handler's error goes to the service's caller, or else to the log. A
  // build from before PlayersChanged answers that it has no such method,
  // which it says at every report, so the report's error is not logged.
  if (!reply->error().empty() && call.method() != "Serve" && call.method() != "PlayersChanged") {
    Log(reply->error());
  }
  if (instance_->Slow()) {
    Slowed(instance_->Report());
  }
  return reply;
}

std::expected<std::string, std::string> WasmPlugin::Serve(const wasm::ServiceCall& call) {
  auto reply = mod_.Serve(call);
  if (!reply) {
    return std::unexpected(reply.error());
  }
  return std::move(*reply->mutable_payload());
}

void WasmPlugin::World() {
  // Restart movement and tell the mod the world began.
  Move();
  floor_known_ = false;
  wasm::WorldEvent event;
  event.set_map(*map_);
  static_cast<void>(mod_.World(event));
}

void WasmPlugin::Move() {
  // Only a running QuakeWorld mod moves players, in a game and only once.
  if (movement_ || !instance_ || !GameOpen() ||
      manifest_.movement().model() != wasm::Movement::MODEL_QUAKEWORLD) {
    return;
  }

  // Build the server's movement model.
  auto movement = quake::PlayerMovement::Create(collision_, manifest_.movement().scale());
  if (!movement) {
    Log("movement is unavailable: " + movement.error());
    return;
  }
  movement_ = std::move(*movement);

  // Step the commands of each hero the mod serves through it.
  auto serves = [this](int32_t slot) {
    return scope_.Serves(slot);
  };
  auto stepping = host_.game.StepWith(this, name_, serves, [this](gameinterop::MovementCall& call) {
    const auto ground = call.ground_entity;
    if (!movement_->Step(call)) {
      return false;
    }
    // The hook does not replicate the step, so a changed ground goes out
    // here.
    if (call.ground_entity != ground) {
      static_cast<void>(gameinterop::NotifyEntityStateChanged(call.pawn));
    }
    return true;
  });
  if (!stepping) {
    Log("movement is unavailable: " + stepping.error());
    movement_.reset();
  }
}

void WasmPlugin::Steer() {
  // Tell the mod about each landing.
  if (!movement_) {
    return;
  }
  for (const auto& landing : movement_->TakeLandings()) {
    // Find the player who landed and what they landed on.
    const auto player = hero_slots_.find(landing.player);
    if (player == hero_slots_.end()) {
      continue;
    }
    const auto on = landing.on == 0 ? hero_slots_.end() : hero_slots_.find(landing.on);

    // Tell the mod, which may stop movement.
    wasm::movement::LandedEvent event;
    event.set_player(player->second);
    event.set_on(on == hero_slots_.end() ? -1 : on->second);
    event.set_speed(landing.speed);
    static_cast<void>(mod_.Landed(event));
    if (!movement_) {
      return;
    }
  }

  // Hand the model the current heroes.
  std::vector<quake::PlayerMovement::Player> players;
  hero_slots_.clear();
  for (const auto& hero : game_.Heroes()) {
    players.push_back({.pawn = hero.pawn, .handle = hero.handle, .feet = hero.feet});
    hero_slots_.emplace(hero.handle, hero.slot);
  }
  movement_->SetPlayers(std::move(players));
  if (floor_known_) {
    return;
  }

  // Heroes spawn in the air, so a trace down names the world entity they land
  // on before any has.
  auto trace = engine_->Trace();
  if (!trace || !(*trace)->IsReady()) {
    return;
  }
  gameinterop::TraceOptions options;
  options.interacts_with = gameinterop::TraceMask(gameinterop::TraceLayer::kSolid);
  auto floor = (*trace)->Query({0, 0, 100}, {0, 0, -100}, gameinterop::TraceLine{}, options);
  if (floor && floor->entity_handle) {
    movement_->SetWorld(*floor->entity_handle);
  }
  floor_known_ = true;
}

void WasmPlugin::DeliverGameEvents() {
  for (const auto& change : game_.TakeButtonChanges()) {
    // Tell the mod about each change while it runs.
    if (!instance_) {
      return;
    }
    wasm::InputEvent event;
    event.set_player(change.slot);
    event.set_pressed(change.pressed);
    event.set_released(change.released);
    static_cast<void>(mod_.Input(event));
  }
  for (const auto& launch : game_.TakeLaunches()) {
    if (!instance_) {
      return;
    }
    static_cast<void>(mod_.Launch(launch));
  }
  for (const auto& restored : game_.TakeRestored()) {
    // Tell the mod about each restore while it runs.
    if (!instance_) {
      return;
    }
    wasm::players::RestoredEvent event;
    event.set_player(restored.slot);
    event.set_error(restored.error);
    static_cast<void>(mod_.Restored(event));
  }
  if (auto restored = game_.TakeNpcsRestored(); restored && instance_) {
    wasm::npcs::NpcsRestoredEvent event;
    event.set_error(*restored);
    static_cast<void>(mod_.NpcsRestored(event));
  }
}

void WasmPlugin::DeliverServiceReplies() {
  for (const auto& replied : service_calls_.Take(std::chrono::steady_clock::now())) {
    // Tell the mod of each ended call while it runs.
    if (!instance_) {
      return;
    }
    const auto delivered = std::chrono::steady_clock::now();
    static_cast<void>(mod_.ServiceReplied(replied));
    if (replied.payload().size() > kLargeReply) {
      log_->Line(name_, std::format("took a {} KiB service reply in {:.1f} ms",
                                    replied.payload().size() >> 10,
                                    std::chrono::duration<double, std::milli>(
                                        std::chrono::steady_clock::now() - delivered)
                                        .count()));
    }
  }
}

void WasmPlugin::DeliverConvarAnswers() {
  // A mod with a waiting query has installed the host's queries.
  if (convar_queries_.Empty() || !instance_) {
    return;
  }
  auto queries = host_.game.ConvarQueries();
  if (!queries) {
    return;
  }
  for (const auto& answered : convar_queries_.Take(wasm::ConvarAsker::Of(**queries))) {
    // An answer that halts the mod ends the delivery.
    if (!instance_) {
      return;
    }
    static_cast<void>(mod_.ConvarAnswered(answered));
  }
}

void WasmPlugin::DropConvarQueries() {
  if (convar_queries_.Empty()) {
    return;
  }
  auto queries = host_.game.ConvarQueries();
  const auto asker = queries ? std::optional(wasm::ConvarAsker::Of(**queries)) : std::nullopt;
  convar_queries_.Drop(asker ? &*asker : nullptr);
}

void WasmPlugin::Unsubscribe() {
  // Drop the player and combat subscriptions.
  players_.Reset();
  combat_.Reset();
  combat_unavailable_ = false;
  adjusted_.reset();
  sampled_.reset();

  // Drop the queued fights, and stop the game reporting the modifier events
  // the mod watched.
  for (const auto id : fought_.Clear()) {
    engine_->UnwatchModifierEvent(id);
  }
}

}  // namespace modlock::wasm
