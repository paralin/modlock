//go:build deps_only

#include "wasm/players/movement_steps.h"

#include <algorithm>
#include <utility>

#include "modlock/gameinterop/connection_tracker.h"
#include "modlock/gameinterop/entity_abi.h"
#include "wasm/core/values.h"
#include "wasm/players/hero_movement.h"

namespace modlock::wasm {

using gameinterop::CommandHook;
using gameinterop::MovementCall;
using gameinterop::MovementHook;

namespace {

// The movement buttons the game holds beside the movement axes.
constexpr uint64_t kInForward = 1u << 3;     // IN_FORWARD
constexpr uint64_t kInBack = 1u << 4;        // IN_BACK
constexpr uint64_t kInMoveLeft = 1u << 9;    // IN_MOVELEFT
constexpr uint64_t kInMoveRight = 1u << 10;  // IN_MOVERIGHT
constexpr uint64_t kMoveKeys = kInForward | kInBack | kInMoveLeft | kInMoveRight;

// MoveKeys returns the movement buttons that match the forward and left axes.
uint64_t MoveKeys(float forward, float left) {
  return (forward > 0 ? kInForward : 0) | (forward < 0 ? kInBack : 0) |
         (left > 0 ? kInMoveLeft : 0) | (left < 0 ? kInMoveRight : 0);
}

}  // namespace

Result<> MovementSteps::Hold() {
  // Keep the hook only while a mod or a steered bot moves heroes.
  if (table_.Empty() &&
      std::ranges::none_of(*this, [](const HeroMovement* mover) { return mover->Moves(); })) {
    hook_.reset();
    commands_.clear();
    return {};
  }
  if (!hook_) {
    MODLOCK_TRY(hook, MovementHook::Install([this](MovementCall& call) { return Step(call); }));
    hook_ = std::move(*hook);
  }
  return {};
}

Result<> MovementSteps::StepWith(const void* owner, std::string mod, StepTable::Serves serves,
                                 MovementHook::Handler step) {
  MODLOCK_CHECK(table_.Set(owner, std::move(mod), std::move(serves), std::move(step)));

  // A step without the hook never runs, so it goes.
  auto held = Hold();
  if (!held) {
    static_cast<void>(table_.Set(owner, {}, nullptr, nullptr));
  }
  return held;
}

std::optional<CommandHook::Command> MovementSteps::Driven(int32_t slot) {
  // The first mod driving the slot answers; its press counts once.
  for (auto* mover : *this) {
    if (auto* drive = mover->DriveOf(slot)) {
      const auto command = *drive;
      drive->pressed = 0;
      return command;
    }
  }

  // A steered bot sends the recorded command as its own.
  if (!gameinterop::ConnectionTracker::StateForSlot(slot).is_bot) {
    return std::nullopt;
  }
  for (auto* mover : *this) {
    if (const auto* steering = mover->SteerOf(slot)) {
      return CommandHook::Command{.angles = Floats(steering->facing()),
                                  .forward = steering->command().forward(),
                                  .left = steering->command().left(),
                                  .held = steering->command().held()};
    }
  }
  return std::nullopt;
}

bool MovementSteps::Step(MovementCall& call) {
  // Note the ground the last step stood on.
  if (call.ground_entity != MovementHook::kNoGround) {
    ground_ = call.ground_entity;
  }

  // A driven bot's axes and view reach movement here: the game rebuilds them,
  // and the movement keys, from the bot's own state after ProcessUsercmds,
  // which keeps only the buttons the drive wrote there. The step stays native.
  for (auto* mover : *this) {
    if (const auto* drive = mover->DriveOf(call.slot)) {
      call.forward = drive->forward;
      call.left = drive->left;
      call.buttons[0] = (call.buttons[0] & ~kMoveKeys) | MoveKeys(drive->forward, drive->left);
      Face(*mover, call, drive->angles);
      Record(call);
      return false;
    }
  }

  // Record the command for the mod to read, then steer a bot that replays a
  // recorded one, or else run the player's mod's step.
  Record(call);
  for (auto* mover : *this) {
    if (auto* steering = mover->SteerOf(call.slot)) {
      return Replay(*mover, *steering, call);
    }
  }
  return table_.Step(call);
}

void MovementSteps::Record(const MovementCall& call) {
  if (!call.pawn) {
    return;
  }

  // The tick's first command fixes its starting ground; later commands add
  // their presses and leave the last buttons and axes.
  auto& [command, stepped] = commands_[call.pawn];
  if (!std::exchange(stepped, true)) {
    command.set_grounded(call.ground_entity != MovementHook::kNoGround);
  }
  command.set_held(call.buttons[0]);
  command.set_changed(command.changed() | call.buttons[1]);
  command.set_scroll(command.scroll() | call.buttons[2]);
  command.set_forward(call.forward);
  command.set_left(call.left);
  command.set_up(call.up);
}

bool MovementSteps::Replay(HeroMovement& mover, movement::Steering& steering, MovementCall& call) {
  // The recorded command drives the game's own movement, abilities and
  // animation for this step, and the recorded view steers it and becomes the
  // hero's aim.
  auto& command = *steering.mutable_command();
  call.buttons = {command.held(), command.changed(), command.scroll()};
  call.forward = command.forward();
  call.left = command.left();
  call.up = command.up();
  Face(mover, call, Floats(steering.facing()));

  // A press counts once, though the command stays for the ticks after.
  command.set_changed(0);
  command.set_scroll(0);

  // A pose counts once too: on the ticks before the next Steer, as when the
  // mod skips a slow frame, the game's own step carries the held command on
  // from it rather than pinning the hero where it stood.
  if (!steering.has_position()) {
    return false;
  }

  // The step then ends exactly on the recorded pose, on the ground the heroes
  // stand on when its own step left it in the air.
  call.origin = Floats(steering.position());
  call.velocity = Floats(steering.velocity());
  Settle(call, steering.grounded());
  steering.clear_position();
  steering.clear_velocity();
  return true;
}

void MovementSteps::Settle(MovementCall& call, bool grounded) {
  const auto ground = call.ground_entity;
  if (!grounded) {
    call.ground_entity = MovementHook::kNoGround;
  } else if (ground == MovementHook::kNoGround) {
    call.ground_entity = ground_;
  }
  if (call.ground_entity != ground) {
    static_cast<void>(gameinterop::NotifyEntityStateChanged(call.pawn));
  }
}

void MovementSteps::Face(HeroMovement& mover, MovementCall& call,
                         const std::array<float, 3>& angles) {
  // The yaw turns the body, as HeroMovement::MovePlayer does. The bot's own
  // command set the view and the body before this step, and the eye angles
  // alone leave the body at the bot's yaw, so the hero would run sideways.
  call.angles = angles;
  mover.Aim(call.pawn, call.angles);
  if (auto motion = services_.motion()) {
    const std::array<float, 3> body{0, call.angles[1], 0};
    (*motion)->set_angles(call.pawn, body.data());
  }
}

std::optional<movement::MovementCommand> MovementSteps::Take(const void* pawn) {
  const auto found = commands_.find(pawn);
  if (found == commands_.end()) {
    return std::nullopt;
  }

  // Hand the command over, keeping the held buttons and clearing the presses.
  auto& [command, stepped] = found->second;
  auto taken = command;
  command.set_changed(0);
  command.set_scroll(0);
  stepped = false;
  return taken;
}

}  // namespace modlock::wasm
