#pragma once

#include "modlock/gameinterop/movement_hook.h"
#include "modlock/step/step_module.h"

namespace modlock::wasm {

// StepCommand is the step module's input for the command a native movement
// step is about to run. Its axes are the command's own, not the native step's
// adjusted copies, so a module sees every value the player's game sent, as the
// player's game sees it when it predicts the same step: an axis with no
// movement button held, a value past -1 to 1, or one that is not finite.
inline step::Command StepCommand(const gameinterop::MovementCall& call) {
  return {
      .number = call.command + 1,
      .seconds = step::CommandSeconds(call.ticks, call.fractions),
      .angles = call.angles,
      .forward = call.command_axes[0],
      .left = call.command_axes[1],
      .up = call.command_axes[2],
      .buttons = call.buttons,
  };
}

}  // namespace modlock::wasm
