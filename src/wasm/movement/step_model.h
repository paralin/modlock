#pragma once

#include <cstdint>
#include <expected>
#include <functional>
#include <map>
#include <optional>
#include <string>
#include <string_view>
#include <variant>

#include "modlock/gameinterop/movement_hook.h"
#include "modlock/step/step_channel.h"
#include "modlock/step/step_module.h"
#include "src/wasm/movement/movement.pb.h"
#include "wasm/core/module.h"
#include "wasm/host_service.gen.h"
#include "wasm/players/roster.h"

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
//
// It also serves the step channel (modlock/step/step_channel.h): a player
// whose game reports the digest of the module it steps with receives the
// hero's state block after each step, and a released block when the hero
// returns to the game's own movement, so the player's game can predict its
// hero's steps.
class StepModel final : public Module, public SteppingCalls {
 public:
  // services and players outlive the movement; serves reports whether the
  // mod serves a player's slot, so its step moves only its own players, and
  // mod names the mod in the host's log.
  StepModel(GameServices& services, Roster& players, std::function<bool(int32_t)> serves,
            std::function<std::string()> mod);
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

  // Report reads a player's console line, and when it is the step
  // channel's report, notes the module the player's game holds. It claims
  // the line while the mod has a step module, so no other mod's report
  // lands in the same frame's dispatch.
  bool Report(int32_t slot, std::string_view line);

  // Leave forgets the slot and its report.
  void AfterLeave(int32_t slot) override;

  // WorldEnding and Clear forget every player and let the movement hook go.
  void AfterWorldEnding() override;
  void AfterClear() override;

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

  // Matches reports whether the player's game holds the mod's module.
  bool Matches(int32_t slot) const;

  // Publish sends the player's game a block; a block that cannot be sent is
  // logged once, and the server's movement goes on.
  void Publish(int32_t slot, const step::Block& block);

  // Release tells a player's game that holds the module that the game's own
  // movement moves the hero from command on.
  void Release(int32_t slot, int32_t command);

  // Forget drops every player and the handler.
  void Forget();

  GameServices& services_;
  Roster& players_;
  std::function<bool(int32_t)> serves_;
  std::function<std::string()> mod_;
  // module_ is the manifest's step module, or why it is missing; it is
  // absent while the manifest names none.
  std::optional<std::expected<step::StepModule, std::string>> module_;
  std::map<int32_t, Stepping> stepping_;
  // reports_ holds the digest each player's game reported.
  std::map<int32_t, step::Digest> reports_;
  // unsent marks a block that could not be sent, which is logged once.
  bool unsent_ = false;
  // held marks the installed movement handler.
  bool held_ = false;
};

}  // namespace modlock::wasm
