#include "wasm/runtime/game.h"

#include <ranges>
#include <utility>

namespace modlock::wasm {

Game::Game(GameHost& host, EngineHost* engine, GameOwner& owner, std::string mod)
    : roster(host.services, host.input,
             [&owner](players::PlayersResponse& players) { owner.Describe(players); }),
      world(host.services, host.sight, engine),
      match(host.services, world),
      apart(host.sight, roster),
      fields(host.services, world),
      modifiers(host.services, roster, world),
      heroes(host.services, roster),
      camera(host.services, host.sight, roster, world, modifiers),
      movement(host.services, host.steps, host.input, roster, world, modifiers),
      stepping(
          host.services, host.steps, roster, [&owner](int32_t slot) { return owner.Serves(slot); },
          mod),
      input(host.services, host.input, host.controllers),
      projectiles(host.services, host.impacts, roster,
                  [&owner](const combat::ImpactEvent& event) { owner.Impacted(event); }),
      restores(host.services, roster, world, modifiers, heroes),
      seating(host.services, roster, modifiers,
              [&owner](int32_t slot) { return owner.Serves(slot); }),
      voice(host.voice, roster),
      cues(host.cues, engine),
      effects(host.services, host.console, engine, roster, std::move(mod)),
      services_(host.services) {}

HostCalls Game::Calls(PluginCalls& plugin) {
  return {
      .plugin = &plugin,
      .players = &roster,
      .world = &world,
      .match = &match,
      .fields = &fields,
      .modifiers = &modifiers,
      .heroes = &heroes,
      .camera = &camera,
      .movement = &movement,
      .stepping = &stepping,
      .input = &input,
      .projectiles = &projectiles,
      .restores = &restores,
      .seating = &seating,
      .voice = &voice,
      .cues = &cues,
      .effects = &effects,
  };
}

void Game::WorldStarting() {
  for (auto* module : modules_) {
    module->WorldStarting();
  }
}

void Game::WorldReady() {
  // Each lookup is kept once found; one that fails here is reported by the
  // call that needs it.
  static_cast<void>(services_.heroes());
  static_cast<void>(services_.entity_calls());
  static_cast<void>(services_.selection());
  for (auto* module : modules_) {
    module->WorldReady();
  }
}

void Game::Frame() {
  for (auto* module : std::views::reverse(modules_)) {
    module->Frame();
  }
}

void Game::WorldEnding() {
  for (auto* module : std::views::reverse(modules_)) {
    module->WorldEnding();
  }
}

void Game::Leave(int32_t slot) {
  for (auto* module : std::views::reverse(modules_)) {
    module->Leave(slot);
  }
}

void Game::Clear() {
  for (auto* module : std::views::reverse(modules_)) {
    module->Clear();
  }
}

}  // namespace modlock::wasm
