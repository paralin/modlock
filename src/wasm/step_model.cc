//go:build deps_only

#include "wasm/step_model.h"

#include <algorithm>
#include <cstring>
#include <iostream>
#include <utility>

#include "wasm/game.h"
#include "wasm/step_command.h"

namespace modlock::wasm {
StepModel::StepModel(GameServices& services, Roster& players)
    : services_(services), players_(players) {}

StepModel::~StepModel() {
  Forget();
}

void StepModel::Use(std::optional<std::expected<step::StepModule, std::string>> module) {
  // The players' games predict with the old module until told otherwise.
  for (const auto& [slot, stepping] : stepping_) {
    if (const auto* running = std::get_if<Running>(&stepping)) {
      Release(slot, *running, running->command.value_or(0) + 1);
    }
  }
  Forget();
  module_ = std::move(module);
}

std::expected<void, std::string> StepModel::StepMovement(
    const movement::StepMovementRequest& request) {
  const auto slot = request.player();

  // Without a state, return the hero to the game's own movement.
  if (!request.has_state()) {
    if (const auto found = stepping_.find(slot); found != stepping_.end()) {
      if (const auto* running = std::get_if<Running>(&found->second)) {
        Release(slot, *running, running->command.value_or(0) + 1);
      }
      stepping_.erase(found);
    }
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
  const auto command = StepCommand(call);
  step::Motion motion{
      .origin = call.origin,
      .velocity = call.velocity,
      .grounded = call.ground_entity != gameinterop::MovementHook::kNoGround,
  };
  if (auto stepped = (*module_)->Step(command, motion, running->state); !stepped) {
    // The game's own movement takes the hero back; say so once.
    std::cerr << "mod step movement: player " << call.slot << ": " << stepped.error() << '\n';
    Release(call.slot, *running, command.number);
    found->second = Failed{.error = std::move(stepped.error())};
    return false;
  }

  // Publish the module's motion.
  call.origin = motion.origin;
  call.velocity = motion.velocity;
  services_.Settle(call, motion.grounded);
  running->command = command.number;

  // Send the player's game the block when it lacks it.
  const auto block = running->state.view();
  const bool known = running->sent && running->sent->size == block.size() &&
                     std::equal(block.begin(), block.end(), running->sent->bytes.begin());
  if (!known && Matches(call.slot) &&
      Publish(call.slot, step::Block{.command = command.number,
                                     .kind = step::Block::Kind::kRunning,
                                     .state = running->state})) {
    running->sent = running->state;
  }
  return true;
}

bool StepModel::Report(int32_t slot, std::string_view line) {
  // Read "<command> <digest>"; anything but a digest withdraws the report.
  const auto name_end = std::min(line.find(' '), line.size());
  if (line.substr(0, name_end) != step::kReportCommand) {
    return false;
  }
  auto argument = line.substr(name_end);
  argument.remove_prefix(std::min(argument.find_first_not_of(' '), argument.size()));
  argument = argument.substr(0, std::min(argument.find(' '), argument.size()));
  if (const auto digest = step::ParseDigest(argument)) {
    reports_.insert_or_assign(slot, *digest);
  } else {
    reports_.erase(slot);
  }

  // The player's game holds no block of ours yet, so the next step owes one.
  if (const auto found = stepping_.find(slot); found != stepping_.end()) {
    if (auto* running = std::get_if<Running>(&found->second)) {
      running->sent.reset();
    }
  }
  return module_ && *module_;
}

bool StepModel::Matches(int32_t slot) const {
  const auto found = reports_.find(slot);
  return found != reports_.end() && module_ && *module_ && found->second == (*module_)->digest();
}

bool StepModel::Publish(int32_t slot, const step::Block& block) {
  auto messages = services_.Messages();
  auto sent = messages
                  ? (*messages)->CustomGameEvent(slot, step::kBlockEvent, step::EncodeBlock(block))
                  : std::expected<void, std::string>(std::unexpected(messages.error()));
  if (!sent) {
    // Prediction misses the block, and the server's movement goes on; say
    // so once.
    if (!unsent_) {
      std::cerr << "mod step movement: cannot send a state block: " << sent.error() << '\n';
      unsent_ = true;
    }
    return false;
  }
  return true;
}

void StepModel::Release(int32_t slot, const Running& running, int32_t command) {
  if (running.sent && Matches(slot)) {
    static_cast<void>(
        Publish(slot, step::Block{.command = command, .kind = step::Block::Kind::kReleased}));
  }
}

void StepModel::Leave(int32_t slot) {
  stepping_.erase(slot);
  reports_.erase(slot);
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
