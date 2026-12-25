#pragma once

#include <array>
#include <cstdint>
#include <expected>
#include <functional>
#include <string>
#include <string_view>
#include <vector>

#include "modlock/gameinterop/connection_tracker.h"
#include "modlock/gameinterop/movement_hook.h"

namespace modlock::wasm {

// StepTable runs each hero's server movement through the step of the mod
// that serves the hero's player, so mods that each serve some of a server's
// players can each move theirs with their own step while the rest keep the
// game's own movement.
//
// Each mod that steps registers a stepper: its step and the players it
// serves. Each mod limited to some players registers its scope too, whether
// or not it steps. A host nests its games' scopes, as a game serving all its
// players around a few seated in another, so the narrowest scope serving a
// player is the innermost game holding them, and that game alone moves them.
// Among scopes of one width the newer game is the inner one, as a stage the
// Commons started serves the same players as the Commons until it seats some,
// and a successor serves those of the game it replaces. A stepper is as old
// as its mod's scope, or as its own first step when the mod has none.
//
// A slot table names, for each player slot, the step that moves it: the
// newest step of the newest game among the narrowest scopes serving the slot,
// or none, which leaves the game's own movement. So a player held by a game
// without a step, or one whose step has not registered yet, moves by the
// game's own movement and never by the step of a game around it. A mod
// serving every player registers no scope, so one without a step never takes
// a player from another's step. Two scopes that share players without one
// containing the other have no innermost game: the table still gives each
// slot a step or none, and warns once per rebuild. Two steppers that both
// serve every player are refused.
//
// The table is rebuilt whenever a stepper comes, goes or changes its players,
// so a step reads one array entry. A player moved to another mod's players
// takes that mod's step on the first step after the rebuild.
//
// Everything runs on the engine thread.
class StepTable {
 public:
  using Handler = gameinterop::MovementHook::Handler;

  // Serves reports whether a stepper serves the player in slot; it is read
  // only while the table rebuilds.
  using Serves = std::function<bool(int32_t slot)>;

  // Warn receives a warning about the steppers, one line each.
  using Warn = std::function<void(std::string_view line)>;

  // The table warns through warn, or on standard error without one.
  explicit StepTable(Warn warn = nullptr);

  // Set registers owner's step, from the mod named mod, for the players
  // serves names, replacing any step owner had while keeping its age, or
  // removes owner when step is empty. owner only identifies the stepper. It
  // refuses a step serving every player while another mod's step does, and
  // leaves the table as it was.
  std::expected<void, std::string> Set(const void* owner, std::string mod, Serves serves,
                                       Handler step);

  // Scope registers game, the mod named mod, as a game limited to the
  // players serves names, replacing any scope game had, or removes it when
  // serves is empty. game only identifies the scope, and is distinct from
  // the owner of any step the mod registers.
  void Scope(const void* game, std::string mod, Serves serves);

  // Rescope rebuilds the slot table after a stepper's or a scope's players
  // changed.
  void Rescope();

  // Empty reports whether no stepper is registered.
  [[nodiscard]] bool Empty() const { return steppers_.empty(); }

  // Step runs the step of the slot's stepper, and reports whether it
  // replaced the game's motion; a slot without one keeps the game's own.
  bool Step(gameinterop::MovementCall& call) const;

 private:
  struct Stepper {
    const void* owner = nullptr;
    std::string mod;
    Serves serves;
    Handler step;
    // born orders the stepper's first step among the steppers and scopes.
    uint64_t born = 0;
  };

  // Game is a limited mod's scope.
  struct Game {
    const void* game = nullptr;
    std::string mod;
    Serves serves;
    // born orders the scope's first registration.
    uint64_t born = 0;
  };

  // Served returns the bits of the slots serves names.
  static uint64_t Served(const Serves& serves);

  // steppers_ holds the registered steppers, oldest first.
  std::vector<Stepper> steppers_;
  // games_ holds the limited mods' scopes.
  std::vector<Game> games_;
  // born_ counts the registrations, giving each its age.
  uint64_t born_ = 0;
  // slots_ points into steppers_ at each slot's step, or holds null; it is
  // rebuilt after every change to steppers_.
  std::array<const Handler*, gameinterop::kMaxPlayerSlots> slots_{};
  Warn warn_;
};

}  // namespace modlock::wasm
