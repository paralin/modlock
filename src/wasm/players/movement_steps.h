#pragma once

#include <array>
#include <cstdint>
#include <map>
#include <optional>
#include <string>

#include "modlock/gameinterop/command_hook.h"
#include "modlock/gameinterop/movement_hook.h"
#include "src/wasm/movement/movement.pb.h"
#include "try.h"
#include "wasm/core/services.h"
#include "wasm/core/sources.h"
#include "wasm/players/step_table.h"

namespace modlock::wasm {

class HeroMovement;

// MovementSteps is the host-wide server movement hook, held while a mod
// steps, watches, drives or steers a hero. Each step of a hero records its
// command, then runs the first of these that moves the player: a mod's drive,
// a mod's steering, or the step of the mod that serves them.
class MovementSteps : public Sources<HeroMovement> {
 public:
  explicit MovementSteps(GameServices& services) : services_(services) {}

  // Hold installs or removes the hook to match what the mods need of it.
  Result<> Hold();

  // StepWith runs owner's step, from the mod named mod, for the server
  // movement of each hero whose player serves names and no Steer replays, as
  // a mod's own movement model does; an empty step stops it. Mods serving
  // different players step at once, and a player two mods serve takes the
  // narrower one's step (StepTable).
  Result<> StepWith(const void* owner, std::string mod, StepTable::Serves serves,
                    gameinterop::MovementHook::Handler step);

  // Scope registers game, the mod named mod, as a game limited to the players
  // serves names, or removes it when serves is empty, so its players never
  // take the step of a game around it (StepTable::Scope).
  void Scope(const void* game, std::string mod, StepTable::Serves serves) {
    table_.Scope(game, std::move(mod), std::move(serves));
  }

  // Rescope gives each player the step of the mod that now serves them, after
  // a mod's players changed.
  void Rescope() { table_.Rescope(); }

  // Settle ends a step that replaced the game's motion in the air or on the
  // ground: on the ground the hero stood on, or else the one the heroes last
  // stood on, and replicates a change, which the hook does not.
  void Settle(gameinterop::MovementCall& call, bool grounded);

  // Take returns the commands pawn ran since the previous call, folded.
  std::optional<movement::MovementCommand> Take(const void* pawn);

  // Driven returns the command the first mod that drives slot gives it, and
  // spends that command's presses.
  std::optional<gameinterop::CommandHook::Command> Driven(int32_t slot);

 private:
  // Folded is a pawn's commands since they were last taken, and whether the
  // tick's first one is among them.
  struct Folded {
    movement::MovementCommand command;
    bool stepped = false;
  };

  // Step handles one step of a hero, and reports whether it replaced the
  // game's motion.
  bool Step(gameinterop::MovementCall& call);

  // Record folds the command being stepped into its pawn's.
  void Record(const gameinterop::MovementCall& call);

  // Replay runs steering's command and pose as the step, and reports whether
  // it replaced the game's motion.
  bool Replay(HeroMovement& mover, movement::Steering& steering, gameinterop::MovementCall& call);

  // Face points a bot's step and hero along angles in place of the view its
  // own command set: the step's view, the hero's aim, and the body's yaw.
  void Face(HeroMovement& mover, gameinterop::MovementCall& call,
            const std::array<float, 3>& angles);

  GameServices& services_;
  StepTable table_;
  std::map<const void*, Folded> commands_;
  // ground_ is the last entity any hero stood on.
  uint32_t ground_ = gameinterop::MovementHook::kNoGround;
  std::optional<gameinterop::MovementHook> hook_;
};

}  // namespace modlock::wasm
