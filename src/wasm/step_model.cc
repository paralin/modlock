//go:build deps_only

#include "wasm/step_model.h"

#include <cstring>
#include <iostream>
#include <utility>

#include "wasm/game.h"

namespace modlock::wasm {
StepModel::StepModel(GameServices& services, Roster& players)
    : services_(services), players_(players) {}

StepModel::~StepModel() {
  Forget();
}

void StepModel::Use(std::optional<std::expected<step::StepModule, std::string>> module) {
  Forget();
  module_ = std::move(module);
}

std::expected<void, std::string> StepModel::StepMovement(
    const movement::StepMovementRequest& request) {
  const auto slot = request.player();

  // Without a state, return the hero to the game's own movement.
  if (!request.has_state()) {
    stepping_.erase(slot);
    return Hold();
  }

  // Check the module, the hero and the block before taking the hero.
  if (!module_) {
    return std::unexpected("the mod's manifest names no step module");
  }
  if (!*module_) {
    return std::unexpected(module_->error());
  }
  if (auto pawn = players_.LivePawn(slot); !pawn) {
    return std::unexpected(pawn.error());
  }
  const auto& bytes = request.state();
  if (bytes.size() > step::kStateLimit) {
    return std::unexpected("a state block holds at most " + std::to_string(step::kStateLimit) +
                           " bytes");
  }

  // Start, or restart, the hero from the block.
  Running running;
  running.state.size = static_cast<uint32_t>(bytes.size());
  std::memcpy(running.state.bytes.data(), bytes.data(), bytes.size());
  stepping_.insert_or_assign(slot, std::move(running));
  if (auto held = Hold(); !held) {
    stepping_.erase(slot);
    return held;
  }
  return {};
}

std::expected<movement::StepStateResponse, std::string> StepModel::StepState(
    const players::PlayerRequest& request) {
  movement::StepStateResponse response;
  const auto found = stepping_.find(request.player());
  if (found == stepping_.end()) {
    return response;
  }
  auto* state = response.mutable_state();
  if (const auto* running = std::get_if<Running>(&found->second)) {
    auto* out = state->mutable_running();
    if (running->command) {
      out->set_command(*running->command);
    }
    const auto block = running->state.view();
    out->set_state(block.data(), block.size());
  } else {
    state->mutable_failed()->set_error(std::get<Failed>(found->second).error);
  }
  return response;
}

bool StepModel::Step(gameinterop::MovementCall& call) {
  // Step only the heroes the mod handed over.
  const auto found = stepping_.find(call.slot);
  if (found == stepping_.end() || !module_ || !*module_) {
    return false;
  }
  auto* running = std::get_if<Running>(&found->second);
  if (!running) {
    return false;
  }

  // Run the module on the command being stepped.
  const step::Command command{
      .number = call.command + 1,
      .seconds = step::CommandSeconds(call.ticks, call.fractions),
      .angles = call.angles,
      .forward = call.forward,
      .left = call.left,
      .up = call.up,
      .buttons = call.buttons,
  };
  step::Motion motion{
      .origin = call.origin,
      .velocity = call.velocity,
      .grounded = call.ground_entity != gameinterop::MovementHook::kNoGround,
  };
  if (auto stepped = (*module_)->Step(command, motion, running->state); !stepped) {
    // The game's own movement takes the hero back; say so once.
    std::cerr << "mod step movement: player " << call.slot << ": " << stepped.error() << '\n';
    found->second = Failed{.error = std::move(stepped.error())};
    return false;
  }

  // Publish the module's motion.
  call.origin = motion.origin;
  call.velocity = motion.velocity;
  services_.Settle(call, motion.grounded);
  running->command = command.number;
  return true;
}

void StepModel::Leave(int32_t slot) {
  stepping_.erase(slot);
  static_cast<void>(Hold());
}

void StepModel::WorldEnding() {
  Forget();
}

void StepModel::Clear() {
  Forget();
}

std::expected<void, std::string> StepModel::Hold() {
  // Hold the handler while some player's hero runs, a failed one included,
  // so the next StepMovement finds it held.
  const bool needed = !stepping_.empty();
  if (needed == held_) {
    return {};
  }
  auto stepping = services_.StepWith(
      needed ? gameinterop::MovementHook::Handler(
                   [this](gameinterop::MovementCall& call) { return Step(call); })
             : nullptr);
  if (!stepping) {
    return stepping;
  }
  held_ = needed;
  return {};
}

void StepModel::Forget() {
  // Releasing the handler cannot fail.
  stepping_.clear();
  static_cast<void>(Hold());
}

}  // namespace modlock::wasm
