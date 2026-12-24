//go:build deps_only

#include <algorithm>
#include <array>
#include <iostream>
#include <utility>
#include <vector>

#include "wasm/game/game.h"
#include "wasm/game/game_internal.h"

namespace modlock::wasm {

namespace {

// The movement buttons the game holds beside the movement axes.
constexpr uint64_t kInForward = 1u << 3;     // IN_FORWARD
constexpr uint64_t kInBack = 1u << 4;        // IN_BACK
constexpr uint64_t kInMoveLeft = 1u << 9;    // IN_MOVELEFT
constexpr uint64_t kInMoveRight = 1u << 10;  // IN_MOVERIGHT
constexpr uint64_t kMoveKeys = kInForward | kInBack | kInMoveLeft | kInMoveRight;
// IN_SPEC_NEXT, IN_SPEC_PREV, IN_SPEC_MODE and IN_SPEC_TOGGLE_TEAM: the buttons a
// spectating player's client sends in place of the others.
constexpr uint64_t kSpectatorButtons = 0xfull << 49;

// MoveKeys returns the movement buttons that match the forward and left axes.
uint64_t MoveKeys(float forward, float left) {
  // Hold the key for each axis direction.
  uint64_t keys = 0;
  if (forward > 0) {
    keys |= kInForward;
  }
  if (forward < 0) {
    keys |= kInBack;
  }
  if (left > 0) {
    keys |= kInMoveLeft;
  }
  if (left < 0) {
    keys |= kInMoveRight;
  }
  return keys;
}

}  // namespace

void GameServices::Input() {
  // Install the hook once the world is ready to take input.
  input_wanted_ = true;
  if (input_ || !world_ready_) {
    return;
  }

  // Resolve the server module and schema the hook needs.
  auto image = Image();
  auto schema = Schema();
  if (!image || !schema) {
    return;
  }

  // Bots take input too, so a mod can press their buttons.
  auto input = gameinterop::AbilityInputHook::Install(
      **image, *schema,
      [this](gameinterop::AbilityInputHook::Input& input) { return Filter(input); },
      [](std::string error) { std::cerr << "mod input: " << error << '\n'; }, true);
  if (!input) {
    std::cerr << "mod input: " << input.error() << '\n';
    return;
  }
  input_ = std::move(*input);

  // The input hook runs only for heroes, so a spectating or dead player's
  // changes come from their commands.
  if (auto commands = Commands(); !commands) {
    std::cerr << "mod input: " << commands.error() << '\n';
  }
}

uint64_t GameServices::Filter(gameinterop::AbilityInputHook::Input& input) {
  // Merge every mod's blocks for this player.
  uint64_t blocked = 0;
  for (auto* changes : inputs_) {
    blocked |= changes->Blocked(input.slot);
  }

  // A press is a button held now that changed for this input; a release is
  // one that changed and is up. Blocking clears a button from the stored
  // state, so the engine reads every later command's button as changed; a
  // blocked button's edges come from the player's last real held mask.
  const uint64_t held = input.buttons[0];
  auto& last = held_[static_cast<size_t>(input.slot)];
  const uint64_t changed = (input.buttons[1] & ~blocked) | ((held ^ last) & blocked);
  last = held;
  const uint64_t pressed = held & changed;
  const uint64_t released = ~held & changed;

  // Queue the changes and add each mod's pending press, then apply the
  // remaps to the input the presses made.
  Record(input.slot, pressed, released);
  for (auto* changes : inputs_) {
    changes->ApplyPress(input);
  }
  for (auto* changes : inputs_) {
    changes->ApplyRemap(input);
  }
  return blocked;
}

uint64_t GameServices::Observed(int32_t slot, uint64_t pressed, uint64_t released) {
  // Commands arrive before the input hook installs; nothing watches them yet.
  if (!input_) {
    return 0;
  }
  if (pressed || released) {
    Record(slot, pressed, released);
  }

  // The input hook withholds a hero's buttons, but a spectating player has no
  // hero for it to run on, so their commands withhold the spectator buttons.
  uint64_t blocked = 0;
  for (auto* changes : inputs_) {
    blocked |= changes->Blocked(slot);
  }
  return blocked & kSpectatorButtons;
}

void GameServices::Record(int32_t slot, uint64_t pressed, uint64_t released) {
  // Drop what the other path recorded lately; without a tick, record all.
  auto& recorded = recorded_[static_cast<size_t>(slot)];
  if (const auto now = Tick()) {
    if (*now - recorded.tick > 2) {
      recorded = {.tick = *now};
    }
    pressed &= ~recorded.pressed;
    released &= ~recorded.released;
    recorded.pressed |= pressed;
    recorded.released |= released;
  }
  if (!pressed && !released) {
    return;
  }
  for (auto* changes : inputs_) {
    changes->Record(slot, pressed, released);
  }
}

std::optional<int32_t> GameServices::Tick() {
  auto server = Server();
  if (!server) {
    return std::nullopt;
  }
  auto clock = (*server)->ReadClock();
  return clock ? std::optional(clock->tick) : std::nullopt;
}

void GameServices::Projectiles() {
  // Install the hook once the world is ready for impacts.
  impacts_wanted_ = true;
  if (impacts_ || !world_ready_) {
    return;
  }

  // Resolve the server module the hook patches.
  auto image = Image();
  if (!image) {
    return;
  }

  // Hook impacts, keeping the hook only when it installs.
  auto hook = gameinterop::ProjectileImpactHook::Install(
      **image, [this](void* entity, const auto& contact, const auto& native) {
        Impact(entity, contact, native);
      });
  if (!hook) {
    std::cerr << "mod projectiles: " << hook.error() << '\n';
    return;
  }
  impacts_ = std::move(*hook);
}

std::expected<void, std::string> GameServices::Transmit() {
  // Install the transmit hook once.
  if (transmit_) {
    return {};
  }
  auto hook =
      gameinterop::TransmitHook::Install([this](gameinterop::TransmitSet& set) { Withhold(set); });
  if (!hook) {
    return std::unexpected(hook.error());
  }
  transmit_ = std::move(*hook);
  return {};
}

std::expected<void, std::string> GameServices::ViewOrigins(void* controller) {
  // Install the view-origin hook once.
  if (view_origins_) {
    return {};
  }

  // The first mod camera that moved the player's view answers.
  auto hook = gameinterop::ViewOriginHook::Install(
      controller, [this](int32_t slot) -> std::optional<std::array<float, 3>> {
        for (const auto* camera : cameras_) {
          if (auto origin = camera->ViewOrigin(slot)) {
            return origin;
          }
        }
        return std::nullopt;
      });
  if (!hook) {
    return std::unexpected(hook.error());
  }
  view_origins_ = std::move(*hook);
  return {};
}

std::expected<void, std::string> GameServices::Commands() {
  // Install once, against the server image.
  if (usercmds_) {
    return {};
  }
  if (usercmds_error_) {
    return std::unexpected(*usercmds_error_);
  }

  // Pawn reads ask every frame, so a hook that cannot install is not retried.
  auto image = Image();
  auto hook = image ? gameinterop::CommandHook::Install(
                          **image, [this](int32_t slot) { return Driven(slot); },
                          [this](int32_t slot, uint64_t pressed, uint64_t released) {
                            return Observed(slot, pressed, released);
                          })
                    : std::unexpected(image.error());
  if (!hook) {
    usercmds_error_ = hook.error();
    return std::unexpected(hook.error());
  }
  usercmds_ = std::move(*hook);
  return {};
}

std::optional<std::array<float, 3>> GameServices::CameraPosition(int32_t slot) {
  if (!Commands()) {
    return std::nullopt;
  }
  return usercmds_->CameraPosition(slot);
}

std::optional<gameinterop::CommandHook::Command> GameServices::Driven(int32_t slot) {
  // The first mod driving the slot answers; its press counts once.
  for (auto* mover : movers_) {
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
  for (auto* mover : movers_) {
    if (const auto* steering = mover->SteerOf(slot)) {
      return gameinterop::CommandHook::Command{.angles = Floats(steering->facing()),
                                               .forward = steering->command().forward(),
                                               .left = steering->command().left(),
                                               .held = steering->command().held()};
    }
  }
  return std::nullopt;
}

void GameServices::Withhold(gameinterop::TransmitSet& set) {
  for (auto* transmitter : transmitters_) {
    transmitter->Withhold(set, cameras_);
  }
}

void GameServices::Impact(void* entity, const gameinterop::TraceResult& contact,
                          const gameinterop::ProjectileImpactHook::NativeImpact& native) {
  // Collect the mods that watch this projectile.
  std::vector<std::pair<ProjectileSource*, combat::ImpactEvent>> watching;
  bool keep = false;
  for (auto* source : projectile_sources_) {
    auto event = source->Watching(entity, contact);
    if (!event) {
      continue;
    }
    keep |= source->KeepsMomentum();
    watching.emplace_back(source, std::move(*event));
  }
  if (watching.empty()) {
    native();
    return;
  }

  // The game's explosion replaces the motion of heroes near it, even with no
  // push of its own.
  std::vector<ProjectileSource::HeroMotion> motions;
  if (keep) {
    motions = watching.front().first->Motions();
  }
  native();
  for (const auto& motion : motions) {
    gameinterop::SetEntityVelocity(motion.pawn, motion.velocity);
  }

  // Tell each watching mod, if it is still loaded.
  for (auto& [source, event] : watching) {
    if (projectile_sources_.Contains(source)) {
      source->Impacted(event);
    }
  }
}

std::expected<void, std::string> GameServices::StepWith(const void* owner, std::string mod,
                                                        StepTable::Serves serves,
                                                        gameinterop::MovementHook::Handler step) {
  if (auto set = step_table_.Set(owner, std::move(mod), std::move(serves), std::move(step)); !set) {
    return set;
  }

  // Install or remove the movement hook to match; a step without the hook
  // never runs, so it goes.
  auto steps = Steps();
  if (!steps) {
    static_cast<void>(step_table_.Set(owner, {}, nullptr, nullptr));
  }
  return steps;
}

std::expected<void, std::string> GameServices::Steps() {
  // Keep the hook only while a mod or a steered bot moves heroes.
  const bool needed =
      !step_table_.Empty() ||
      std::ranges::any_of(movers_, [](const MoverSource* mover) { return mover->Moves(); });
  if (!needed) {
    steps_.reset();
    commands_.clear();
    return {};
  }

  // Install the hook the first time a mover needs it.
  if (steps_) {
    return {};
  }
  auto hook = gameinterop::MovementHook::Install(
      [this](gameinterop::MovementCall& call) { return Step(call); });
  if (!hook) {
    return std::unexpected(hook.error());
  }
  steps_ = std::move(*hook);
  return {};
}

bool GameServices::Step(gameinterop::MovementCall& call) {
  // Note the ground the last step stood on.
  if (call.ground_entity != gameinterop::MovementHook::kNoGround) {
    ground_ = call.ground_entity;
  }

  // A driven bot's step stays native; otherwise a recording or the mod serving
  // the player may replace it.
  const bool driven = Drive(call);
  Fold(call);
  if (driven) {
    return false;
  }
  if (const auto replaced = Steer(call)) {
    return *replaced;
  }
  return step_table_.Step(call);
}

bool GameServices::Drive(gameinterop::MovementCall& call) {
  // A driven bot's axes and view reach movement here: the game rebuilds them,
  // and the movement keys, from the bot's own state after ProcessUsercmds,
  // which keeps only the buttons the drive wrote there.
  for (auto* mover : movers_) {
    if (const auto* drive = mover->DriveOf(call.slot)) {
      call.forward = drive->forward;
      call.left = drive->left;
      call.buttons[0] = (call.buttons[0] & ~kMoveKeys) | MoveKeys(drive->forward, drive->left);
      Face(*mover, call, drive->angles);
      return true;
    }
  }
  return false;
}

void GameServices::Fold(const gameinterop::MovementCall& call) {
  if (!call.pawn) {
    return;
  }

  // The tick's first command fixes its starting ground; later commands add
  // their presses and leave the last buttons and axes.
  auto& [command, stepped] = commands_[call.pawn];
  if (!std::exchange(stepped, true)) {
    command.set_grounded(call.ground_entity != gameinterop::MovementHook::kNoGround);
  }
  command.set_held(call.buttons[0]);
  command.set_changed(command.changed() | call.buttons[1]);
  command.set_scroll(command.scroll() | call.buttons[2]);
  command.set_forward(call.forward);
  command.set_left(call.left);
  command.set_up(call.up);
}

std::optional<bool> GameServices::Steer(gameinterop::MovementCall& call) {
  // Find the mod that replays a recording on the player.
  MoverSource* mover = nullptr;
  movement::Steering* steering = nullptr;
  for (auto* source : movers_) {
    if ((steering = source->SteerOf(call.slot))) {
      mover = source;
      break;
    }
  }
  if (!steering) {
    return std::nullopt;
  }

  // The recorded command drives the game's own movement, abilities and
  // animation for this step, and the recorded view becomes the hero's aim.
  auto& command = *steering->mutable_command();
  call.buttons = {command.held(), command.changed(), command.scroll()};
  call.forward = command.forward();
  call.left = command.left();
  call.up = command.up();
  Face(*mover, call, Floats(steering->facing()));

  // A press counts once, though the command stays for the ticks after.
  command.set_changed(0);
  command.set_scroll(0);

  // A pose counts once too: on the ticks before the next Steer, as when the
  // mod skips a slow frame, the game's own step carries the held command on
  // from it rather than pinning the hero where it stood.
  if (!steering->has_position()) {
    return false;
  }

  // The step then ends exactly on the recorded pose, on the ground the heroes
  // stand on when its own step left it in the air.
  call.origin = Floats(steering->position());
  call.velocity = Floats(steering->velocity());
  Settle(call, steering->grounded());
  steering->clear_position();
  steering->clear_velocity();
  return true;
}

void GameServices::Settle(gameinterop::MovementCall& call, bool grounded) {
  using gameinterop::MovementHook;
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

void GameServices::Face(MoverSource& mover, gameinterop::MovementCall& call,
                        const std::array<float, 3>& angles) {
  // The yaw turns the body, as Game::MovePlayer does. The bot's own command
  // set the view and the body before this step, and the eye angles alone
  // leave the body at the bot's yaw, so the hero would run sideways.
  call.angles = angles;
  mover.Aim(call.pawn, call.angles);
  if (auto motion = Motion()) {
    const std::array<float, 3> body{0, call.angles[1], 0};
    (*motion)->set_angles(call.pawn, body.data());
  }
}

std::optional<movement::MovementCommand> GameServices::Command(const void* pawn) {
  // Find the pawn's command for this tick.
  const auto found = commands_.find(pawn);
  if (found == commands_.end()) {
    return std::nullopt;
  }

  // Hand it over, keeping the held buttons and clearing the presses.
  auto& [command, stepped] = found->second;
  auto taken = command;
  command.set_changed(0);
  command.set_scroll(0);
  stepped = false;
  return taken;
}

}  // namespace modlock::wasm
