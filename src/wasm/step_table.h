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
// serves. A slot table names, for each player slot, the step that moves it:
// that of the stepper with the narrowest scope serving the slot, the newer
// one on a tie, or none, which leaves the game's own movement. A host nests
// its games' scopes, as a game serving all its players around a few seated
// in another, so the narrowest scope is the innermost game; a tie is a game
// handing its players to its successor. Two scopes that share players
// without one containing the other have no innermost game: the table still
// gives each slot a step, and warns once per rebuild. Two steppers that both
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

  // Rescope rebuilds the slot table after a stepper's players changed.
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
  };

  // Served returns the bits of the slots serves names.
  static uint64_t Served(const Serves& serves);

  // steppers_ holds the registered steppers, oldest first.
  std::vector<Stepper> steppers_;
  // slots_ points into steppers_ at each slot's step, or holds null; it is
  // rebuilt after every change to steppers_.
  std::array<const Handler*, gameinterop::kMaxPlayerSlots> slots_{};
  Warn warn_;
};

}  // namespace modlock::wasm
