#pragma once

#include <array>
#include <cstdint>
#include <string>

#include "modlock/engine_host.h"
#include "wasm/combat/effects.h"
#include "wasm/combat/modifier_holds.h"
#include "wasm/combat/projectiles.h"
#include "wasm/core/console.h"
#include "wasm/core/module.h"
#include "wasm/core/services.h"
#include "wasm/host_service.gen.h"
#include "wasm/players/apart_players.h"
#include "wasm/players/camera.h"
#include "wasm/players/controller_table.h"
#include "wasm/players/hero_movement.h"
#include "wasm/players/heroes.h"
#include "wasm/players/input.h"
#include "wasm/players/input_hooks.h"
#include "wasm/players/movement_steps.h"
#include "wasm/players/restores.h"
#include "wasm/players/roster.h"
#include "wasm/players/seating.h"
#include "wasm/players/step_model.h"
#include "wasm/players/voice.h"
#include "wasm/world/cues.h"
#include "wasm/world/fields.h"
#include "wasm/world/match.h"
#include "wasm/world/sight.h"
#include "wasm/world/world.h"

namespace modlock::wasm {

// GameHost is what a host's mods share of the game: the engine services, the
// server console, and the host-wide hooks, each owned by its capability and
// installed the first time a mod needs it. Every member outlives the ones
// declared after it, and the host outlives its mods' games.
struct GameHost {
  GameServices services;
  Console console{services};
  MovementSteps steps{services};
  InputHooks input{services, steps};
  Sight sight;
  Impacts impacts{services};
  VoiceLines voice{services};
  CueFilter cues;
  // controllers holds the controllers players' clients stream for the mods
  // that watch them.
  ControllerTable controllers;

  // WorldReady runs the console lines and installs the hooks that waited for
  // a world.
  void WorldReady() {
    console.WorldReady();
    input.WorldReady();
    impacts.WorldReady();
  }
};

// GameOwner is what a mod's game asks of the plugin that runs it.
class GameOwner {
 public:
  // Serves reports whether the mod serves the player in slot.
  virtual bool Serves(int32_t slot) const = 0;

  // Describe adds what the host knows of each player to the list the Players
  // call returns.
  virtual void Describe(players::PlayersResponse& players) = 0;

  // Impacted delivers a watched projectile's impact to the mod, inside the
  // game's impact.
  virtual void Impacted(const combat::ImpactEvent& event) = 0;

 protected:
  ~GameOwner() = default;
};

// Game is the capability modules that answer one mod's calls into the game.
// Each owns what the mod placed or changed through it and releases that in its
// own lifecycle hooks, so a stopped or reloaded mod leaves nothing behind. The
// calls that reach beyond the game, such as Log, Ui and CallService, belong to
// the plugin.
class Game {
 public:
  // host, engine and owner outlive the game; mod names its mod in the host's
  // log.
  Game(GameHost& host, EngineHost* engine, GameOwner& owner, std::string mod);

  Game(const Game&) = delete;
  Game& operator=(const Game&) = delete;

  // Calls returns the parts that answer the mod's Host calls, with plugin for
  // those that reach beyond the game.
  HostCalls Calls(PluginCalls& plugin);

  // Frame runs once per server frame while the mod runs.
  void Frame();

  // WorldStarting tells the modules that a world starts, before its map spawns.
  void WorldStarting();

  // WorldReady resolves at map load what a mod's calls would otherwise look
  // up in the server module on first use, every recorded signature included,
  // so no first call stalls a frame with players in it.
  void WorldReady();

  // WorldEnding removes what the mod placed before the world goes. What
  // follows the mod, such as its input blocks, stays for the next world.
  void WorldEnding();

  // Leave forgets what the mod set for the player in slot, who left, so the
  // next player there starts clear.
  void Leave(int32_t slot);

  // Clear releases everything the mod holds, as it stops or is replaced.
  void Clear();

  // Each module is built after the modules it reads.
  Roster roster;
  World world;
  Match match;
  ApartPlayers apart;
  Fields fields;
  ModifierHolds modifiers;
  Heroes heroes;
  Camera camera;
  HeroMovement movement;
  StepModel stepping;
  Input input;
  Projectiles projectiles;
  Restores restores;
  Seating seating;
  Voice voice;
  Cues cues;
  // effects keeps no state, so it is not one of the modules.
  Effects effects;

 private:
  // modules_ lists the modules in the order they are built. WorldReady runs
  // them in that order; Frame, WorldEnding, Leave and Clear run them in
  // reverse, so a module's frame work and release come before those of the
  // modules it reads.
  const std::array<Module*, 16> modules_{
      &roster,   &world,    &match, &apart,       &fields,   &modifiers, &heroes, &camera,
      &movement, &stepping, &input, &projectiles, &restores, &seating,   &voice,  &cues};
  GameServices& services_;
};

}  // namespace modlock::wasm
