//go:build deps_only

#include "wasm/players/input_hooks.h"

#include <iostream>
#include <utility>

namespace modlock::wasm {

using gameinterop::AbilityInputHook;
using gameinterop::CommandHook;

void InputHooks::Want() {
  // Install the hook once the world is ready to take input.
  wanted_ = true;
  if (input_ || !world_ready_) {
    return;
  }
  auto image = services_.image();
  auto schema = gameinterop::ResolveSchemaSystem();
  if (!image || !schema) {
    return;
  }

  // Bots take input too, so a mod can press their buttons.
  auto input = AbilityInputHook::Install(
      **image, *schema, [this](AbilityInputHook::Input& input) { return Filter(input); },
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

void InputHooks::WorldReady() {
  world_ready_ = true;
  if (wanted_) {
    Want();
  }
}

uint64_t InputHooks::Blocked(int32_t slot) const {
  uint64_t blocked = 0;
  for (const auto* changes : *this) {
    blocked |= changes->Blocked(slot);
  }
  return blocked;
}

uint64_t InputHooks::Filter(AbilityInputHook::Input& input) {
  // Without the players' commands, take the changes from the hero's input.
  const uint64_t blocked = Blocked(input.slot);
  const uint64_t held = input.buttons[0];
  const uint64_t last = std::exchange(held_[static_cast<size_t>(input.slot)], held);
  if (!commands_ || !*commands_) {
    Record(input.slot, held & ~last, ~held & last);
  }

  // Add each mod's pending press, then apply the remaps to the input the
  // presses made.
  for (auto* changes : *this) {
    changes->ApplyPress(input);
  }
  for (const auto* changes : *this) {
    changes->ApplyRemap(input);
  }
  return blocked;
}

uint64_t InputHooks::Observed(int32_t slot, uint64_t pressed, uint64_t released) {
  // IN_SPEC_NEXT, IN_SPEC_PREV, IN_SPEC_MODE and IN_SPEC_TOGGLE_TEAM: the
  // buttons a spectating player's client sends in place of the others.
  constexpr uint64_t kSpectatorButtons = 0xfull << 49;

  // Commands arrive before the input hook installs; nothing watches them yet.
  if (!input_) {
    return 0;
  }
  Record(slot, pressed, released);

  // The input hook withholds a hero's buttons, but a spectating player has no
  // hero for it to run on, so their commands withhold the spectator buttons.
  return Blocked(slot) & kSpectatorButtons;
}

void InputHooks::Record(int32_t slot, uint64_t pressed, uint64_t released) {
  if (!pressed && !released) {
    return;
  }
  for (auto* changes : *this) {
    changes->Record(slot, pressed, released);
  }
}

Result<> InputHooks::Commands() {
  if (!commands_) {
    commands_ = services_.image().and_then([this](auto* image) {
      return CommandHook::Install(
          *image, [this](int32_t slot) { return steps_.Driven(slot); },
          [this](int32_t slot, uint64_t pressed, uint64_t released) {
            return Observed(slot, pressed, released);
          });
    });
  }
  MODLOCK_CHECK(*commands_);
  return {};
}

std::optional<std::array<float, 3>> InputHooks::CameraPosition(int32_t slot) {
  return Commands() ? (*commands_)->CameraPosition(slot) : std::nullopt;
}

}  // namespace modlock::wasm
