#pragma once

#include <cstdint>
#include <expected>
#include <map>
#include <optional>
#include <string>
#include <variant>

#include "modlock/gameinterop/movement_hook.h"
#include "modlock/step/step_module.h"
#include "src/wasm/movement/movement.pb.h"
#include "wasm/host_service.gen.h"
#include "wasm/module.h"
#include "wasm/roster.h"

namespace modlock::wasm {

class GameServices;

// StepModel moves the heroes a mod hands it with the mod's step module,
// one command at a time, in place of the game's own movement, and keeps each
// such player's state block and the command it follows.
//
// Each player it holds is in one of two states:
//
//   Running  the module steps the hero's commands from a state block;
//   Failed   the module failed for the hero, which the game's own movement
//            moves until the mod hands it over again.
//
// A player it does not hold moves by the game's own movement. A failure,
// whether a trap, an overrun or a refused result, affects only that player,
// and is logged once.
class StepModel final : public Module, public SteppingCalls {
 public:
  // services and players outlive the movement.
  StepModel(GameServices& services, Roster& players);
  ~StepModel() override;

  StepModel(const StepModel&) = delete;
  StepModel& operator=(const StepModel&) = delete;

  // Use sets the step module the mod's manifest names, or why it could not
  // be loaded, which StepMovement then reports, and forgets every player.
  void Use(std::optional<std::expected<step::StepModule, std::string>> module);

  std::expected<void, std::string> StepMovement(
      const movement::StepMovementRequest& request) override;
  std::expected<movement::StepStateResponse, std::string> StepState(
      const players::PlayerRequest& request) override;

  // Leave forgets the slot.
  void Leave(int32_t slot) override;

  // WorldEnding and Clear forget every player and let the movement hook go.
  void WorldEnding() override;
  void Clear() override;

 private:
  struct Running {
    step::State state;
    // command is the last command stepped, absent before the first.
    std::optional<int32_t> command;
  };

  struct Failed {
    std::string error;
  };

  using Stepping = std::variant<Running, Failed>;

  // Step runs the module for one hero's command, and reports whether it
  // replaced the game's motion.
  bool Step(gameinterop::MovementCall& call);

  // Hold installs or removes the movement handler to match whether any
  // player runs.
  std::expected<void, std::string> Hold();

  // Forget drops every player and the handler.
  void Forget();

  GameServices& services_;
  Roster& players_;
  // module_ is the manifest's step module, or why it is missing; it is
  // absent while the manifest names none.
  std::optional<std::expected<step::StepModule, std::string>> module_;
  std::map<int32_t, Stepping> stepping_;
  // held marks the installed movement handler.
  bool held_ = false;
};

}  // namespace modlock::wasm
