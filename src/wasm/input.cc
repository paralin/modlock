//go:build deps_only

#include "wasm/input.h"

#include <algorithm>
#include <cstring>

#include "modlock/gameinterop/entity_abi.h"
#include "wasm/game.h"
#include "wasm/game_internal.h"

namespace modlock::wasm {

Input::Input(GameServices& services) : services_(services) {
  services_.InputSources().Add(&changes_);
}

Input::~Input() {
  services_.InputSources().Remove(&changes_);
  services_.Controllers().Release(this);
}

std::vector<Input::ButtonChange> Input::TakeButtonChanges() {
  return changes_.TakeChanges();
}

void Input::WorldEnding() {
  // A world that ends never delivers the pending presses.
  changes_.DropPresses();
}

void Input::Leave(int32_t slot) {
  changes_.Leave(slot);
  services_.Controllers().Watch(this, slot, false);
}

void Input::Clear() {
  changes_.Clear();
  services_.Controllers().Release(this);
}

// The input calls replace the mod's changes; the shared hook applies them.

std::expected<void, std::string> Input::BlockInput(const wasm::InputRequest& request) {
  changes_.Block(request.buttons());
  services_.Input();
  return {};
}

std::expected<void, std::string> Input::BlockPlayerInput(const wasm::PlayerInputRequest& request) {
  changes_.BlockPlayer(request.player(), request.buttons());
  services_.Input();
  return {};
}

std::expected<void, std::string> Input::Press(const wasm::PlayerInputRequest& request) {
  changes_.Press(request.player(), request.buttons());
  services_.Input();
  return {};
}

std::expected<void, std::string> Input::WatchInput(const wasm::InputRequest& request) {
  changes_.Watch(request.buttons());
  services_.Input();
  return {};
}

std::expected<void, std::string> Input::RemapInput(const wasm::RemapInputRequest& request) {
  changes_.Remap(request);
  services_.Input();
  return {};
}

std::expected<wasm::ButtonsResponse, std::string> Input::Buttons(
    const players::PlayerRequest& request) {
  // Resolve the controller's pawn fields.
  auto pawn_field = services_.Field("CBasePlayerController", "m_hPawn");
  if (!pawn_field) {
    return std::unexpected(pawn_field.error());
  }
  auto hero_field = services_.Field("CCitadelPlayerController", "m_hHeroPawn");
  if (!hero_field) {
    return std::unexpected(hero_field.error());
  }

  // Resolve the button fields and the live entity system.
  auto movement = services_.Field("CBasePlayerPawn", "m_pMovementServices");
  if (!movement) {
    return std::unexpected(movement.error());
  }
  auto buttons = services_.Field("CPlayer_MovementServices", "m_nButtons");
  if (!buttons) {
    return std::unexpected(buttons.error());
  }
  auto entities = gameinterop::ResolveLiveEntitySystem();
  if (!entities) {
    return std::unexpected(entities.error());
  }

  // A player's controller is the entity at index slot + 1. A dead player's
  // input reaches the pawn that observes, so both pawns are read.
  const auto all = gameinterop::EntityInstances(*entities);
  const auto controller = std::ranges::find_if(all, [&](void* entity) {
    const auto handle = gameinterop::ReferenceHandleOf(entity);
    return handle &&
           static_cast<int32_t>(gameinterop::EntityIndexOf(*handle)) == request.player() + 1;
  });
  if (controller == all.end()) {
    return std::unexpected("the player is not connected");
  }
  wasm::ButtonsResponse response;
  for (const auto& field : {*pawn_field, *hero_field}) {
    // Read the pawn's movement services.
    uint32_t handle = 0;
    std::memcpy(&handle, static_cast<unsigned char*>(*controller) + field.offset, sizeof(handle));
    auto* pawn = static_cast<unsigned char*>(gameinterop::EntityInstance(*entities, handle));
    if (pawn == nullptr) {
      continue;
    }
    unsigned char* services = nullptr;
    std::memcpy(&services, pawn + movement->offset, sizeof(services));
    if (services == nullptr) {
      continue;
    }

    // InButtonState holds its vtable, then the held mask.
    uint64_t held = 0;
    std::memcpy(&held, services + buttons->offset + sizeof(void*), sizeof(held));
    response.set_buttons(response.buttons() | held);
  }
  return response;
}

namespace {

// kMaxBindingInputs bounds a command binding's button entries, one per
// command button bit.
constexpr int kMaxBindingInputs = 64;

// AxisSourceError checks that exactly one of a raw axis and a known gamepad
// axis is set.
template <typename Entry>
std::expected<void, std::string> AxisSourceError(const Entry& entry, const char* what) {
  if (entry.has_raw() == entry.has_gamepad()) {
    return std::unexpected(std::string(what) + " needs exactly one of raw and gamepad");
  }
  if (entry.has_gamepad() && (entry.gamepad() == controllers::GAMEPAD_AXIS_UNKNOWN ||
                              !controllers::GamepadAxis_IsValid(entry.gamepad()))) {
    return std::unexpected(std::string(what) + " names no gamepad axis");
  }
  return {};
}

// CheckBinding refuses a command binding the client would ignore part of,
// so a mod learns of its mistake where it made it.
std::expected<void, std::string> CheckBinding(const controllers::CommandBinding& binding) {
  // Each command axis comes from one device axis.
  uint32_t seen = 0;
  for (const auto& axis : binding.axes()) {
    if (axis.axis() <= controllers::COMMAND_AXIS_UNKNOWN ||
        axis.axis() > controllers::COMMAND_AXIS_ROLL) {
      return std::unexpected("a command binding axis names no command axis");
    }
    if ((seen & (1U << axis.axis())) != 0) {
      return std::unexpected("a command binding drives a command axis twice");
    }
    seen |= 1U << axis.axis();
    if (auto ok = AxisSourceError(axis, "a command binding axis"); !ok) {
      return ok;
    }
  }

  // Each button entry has one source and holds some bit.
  if (binding.buttons_size() > kMaxBindingInputs) {
    return std::unexpected("a command binding has more than 64 buttons");
  }
  for (const auto& button : binding.buttons()) {
    const int sources = int(button.has_raw()) + int(button.has_gamepad()) +
                        int(button.has_threshold()) + int(button.has_hat());
    if (sources != 1) {
      return std::unexpected("a command binding button needs exactly one source");
    }
    if (button.bits() == 0) {
      return std::unexpected("a command binding button holds no bits");
    }
    if (button.has_gamepad() && (button.gamepad() == controllers::GAMEPAD_BUTTON_UNKNOWN ||
                                 !controllers::GamepadButton_IsValid(button.gamepad()))) {
      return std::unexpected("a command binding button names no gamepad button");
    }
    if (button.has_hat() && (button.hat().mask() == 0 || button.hat().mask() > 15)) {
      return std::unexpected("a command binding hat mask names no direction");
    }
    if (button.has_threshold()) {
      const auto& threshold = button.threshold();
      if (auto ok = AxisSourceError(threshold, "a command binding threshold"); !ok) {
        return ok;
      }
      if (threshold.direction() != controllers::THRESHOLD_DIRECTION_ABOVE &&
          threshold.direction() != controllers::THRESHOLD_DIRECTION_BELOW) {
        return std::unexpected("a command binding threshold names no direction");
      }
      if (!(threshold.threshold() >= -1.0F && threshold.threshold() <= 1.0F)) {
        return std::unexpected("a command binding threshold lies outside -1 to 1");
      }
      if (!(threshold.hysteresis() >= 0.0F && threshold.hysteresis() <= 2.0F)) {
        return std::unexpected("a command binding hysteresis lies outside 0 to 2");
      }
    }
  }
  return {};
}

}  // namespace

std::expected<void, std::string> Input::WatchControllers(
    const controllers::WatchControllersRequest& request) {
  if (request.player() < 0 || request.player() >= gameinterop::kMaxPlayerSlots) {
    return std::unexpected("no player has that slot");
  }
  if (request.has_binding()) {
    if (!request.watch()) {
      return std::unexpected("a command binding needs a watch");
    }
    if (auto ok = CheckBinding(request.binding()); !ok) {
      return ok;
    }
  }
  services_.Controllers().Watch(this, request.player(), request.watch(),
                                request.has_binding() ? &request.binding() : nullptr);
  return {};
}

void Input::Controllers(google::protobuf::RepeatedPtrField<controllers::PlayerControllers>* out) {
  services_.Controllers().Read(this, out, ControllerTable::Clock::now());
}

}  // namespace modlock::wasm
