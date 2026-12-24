#pragma once

#include <array>
#include <cstdint>
#include <expected>
#include <functional>
#include <memory>
#include <string>

#include "modlock/export.h"

namespace modlock::gameinterop {

// MovementCall is one native player movement step borrowed for its handler.
// Angles are degrees; positions are feet-origin world units and velocities are
// world units per second. A handler may rewrite the angles and input axes as
// well as the buttons; the native step then runs on the rewritten command.
// Ticks and fractions bound the step's share of the command in the engine's
// own time base.
struct MovementCall {
  // services is the pawn's movement-services component; pawn is its owner,
  // or null when the component's owner cannot be verified.
  void* services = nullptr;
  void* pawn = nullptr;
  // slot is the player slot of the pawn's controller, or -1 when the pawn or
  // its controller is unknown.
  int32_t slot = -1;
  // move_type is the pawn's native MoveType_t; preparation freezes use kNone.
  uint8_t move_type = 0;
  // command is the number of the previously processed client command; the
  // command being stepped is command + 1.
  int32_t command = 0;
  std::array<float, 3> angles{};
  // forward, left and up are the axes the native step moves by, -1 to 1 from
  // keys. The game derives them from command_axes: forward stays only while
  // the forward or back button is held, left only while left or right is
  // held, and an axis that is not finite or reaches 10 in magnitude becomes 0.
  float forward = 0;
  float left = 0;
  float up = 0;
  // command_axes are forward, left and up exactly as the player's command
  // carried them, before the game adjusts them. Rewriting them has no effect.
  std::array<float, 3> command_axes{};
  // buttons holds the held, changed and scroll InButtonState masks. A handler
  // may rewrite them; the rest of this command's simulation sees the result.
  std::array<uint64_t, 3> buttons{};
  std::array<int32_t, 2> ticks{};
  std::array<float, 2> fractions{};
  // origin, velocity and ground_entity are inputs; a handler that replaces the
  // step writes its result into them. ground_entity is the pawn's supporting
  // entity handle, or kNoGround while airborne.
  std::array<float, 3> origin{};
  std::array<float, 3> velocity{};
  uint32_t ground_entity = 0;
};

// MovementHook detours the server's native ProcessMovement. The handler runs
// synchronously on the server's movement thread for every step. The native
// step always runs afterward for its per-command bookkeeping. Returning true
// then publishes the handler's origin, velocity and ground entity over the
// native motion. Publishing does not notify replication; the handler notifies
// the pawn when its networked ground entity changes. One hook may exist at a
// time; destruction removes the detour.
class MODLOCK_API MovementHook {
 public:
  using Handler = std::function<bool(MovementCall&)>;

  // kJumpButton is the native InButtonState bit for jump.
  static constexpr uint64_t kJumpButton = 1u << 1;
  // kNoGround is the invalid entity handle stored while a pawn is airborne.
  static constexpr uint32_t kNoGround = 0xffffffffu;
  // kWalking is the MoveType_t of a pawn under ordinary player movement.
  static constexpr uint8_t kWalking = 2;

  static std::expected<MovementHook, std::string> Install(Handler handler);
  MovementHook(MovementHook&&) noexcept;
  MovementHook& operator=(MovementHook&&) noexcept;
  ~MovementHook();
  MovementHook(const MovementHook&) = delete;
  MovementHook& operator=(const MovementHook&) = delete;

 private:
  struct Impl;
  explicit MovementHook(std::unique_ptr<Impl> impl);
  std::unique_ptr<Impl> impl_;
};

}  // namespace modlock::gameinterop
