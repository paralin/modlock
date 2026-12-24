//go:build deps_only

#include <array>
#include <string_view>

#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/keyvalues.h"
#include "modlock/gameinterop/native_user_messages.h"
#include "src/gameinterop/engine/camera.pb.h"
#include "wasm/camera/camera.h"
#include "wasm/game/game.h"
#include "wasm/game/game_internal.h"

namespace modlock::wasm {

namespace {

namespace engine = gameinterop::engine;

// kCameraParams maps each CameraParam, in order, to the game's param.
constexpr std::array kCameraParams = {
    engine::CAMERA_PARAM_DISTANCE,        engine::CAMERA_PARAM_FOV,
    engine::CAMERA_PARAM_TARGET_POSITION, engine::CAMERA_PARAM_VERT_OFFSET,
    engine::CAMERA_PARAM_HORIZ_OFFSET,
};

// NetworkedHandle packs an entity handle as the game sends one in a message:
// the index in the low bits and the low bits of the serial above it.
constexpr uint32_t NetworkedHandle(uint32_t handle) {
  constexpr uint32_t kIndexBits = 14;
  constexpr uint32_t kSerialBits = 10;
  const uint32_t index = gameinterop::EntityIndexOf(handle) & ((1u << kIndexBits) - 1);
  const uint32_t serial = (handle >> gameinterop::kSerialShift) & ((1u << kSerialBits) - 1);
  return index | (serial << kIndexBits);
}

// ContextId is the game's string token for a camera context's name.
uint32_t ContextId(std::string_view context) {
  return gameinterop::MakeMemberName(context).hash;
}

// SetValue writes a camera value as an operation's number or its vector.
template <typename SetNumber, typename MutableVector>
void SetValue(const players::CameraValue& value, SetNumber set_number,
              MutableVector mutable_vector) {
  // A value without a position is a number.
  if (!value.has_position()) {
    set_number(value.number());
    return;
  }

  // Otherwise write the position as the operation's vector.
  engine::MsgVector* vector = mutable_vector();
  vector->set_x(static_cast<float>(value.position().x()));
  vector->set_y(static_cast<float>(value.position().y()));
  vector->set_z(static_cast<float>(value.position().z()));
}

// Each Describe writes one motion as the message's operation and its fields. A
// field a mod omits stays unset, so the game's default applies.
void Describe(const players::CameraHold& in, engine::CameraController& message) {
  message.set_operation(engine::CAMERA_OPERATION_MAINTAIN);
  message.mutable_maintain()->set_duration(in.duration());
}

void Describe(const players::CameraApproach& in, engine::CameraController& message) {
  message.set_operation(engine::CAMERA_OPERATION_APPROACH);
  auto* out = message.mutable_approach();
  SetValue(
      in.value(), [&](float number) { out->set_approach_float(number); },
      [&] { return out->mutable_approach_vector(); });
  if (in.has_speed()) {
    out->set_speed(in.speed());
  }
  if (in.has_default_speed()) {
    out->set_default_speed(in.default_speed());
  }
  if (in.has_acceleration()) {
    out->set_acceleration(in.acceleration());
  }
  out->set_min_duration(in.min_duration());
  out->set_chase_default(in.chase_default());
}

void Describe(const players::CameraSpring& in, engine::CameraController& message) {
  message.set_operation(engine::CAMERA_OPERATION_SPRING);
  auto* out = message.mutable_spring();
  SetValue(
      in.value(), [&](float number) { out->set_target_float(number); },
      [&] { return out->mutable_target_vector(); });
  if (in.has_strength()) {
    out->set_spring_strength(in.strength());
  }
  out->set_min_speed(in.min_speed());
  out->set_max_duration(in.max_duration());
}

void Describe(const players::CameraLerp& in, engine::CameraController& message) {
  message.set_operation(engine::CAMERA_OPERATION_LERP);
  auto* out = message.mutable_lerp();
  SetValue(
      in.start(), [&](float number) { out->set_start_float(number); },
      [&] { return out->mutable_start_vector(); });
  SetValue(
      in.end(), [&](float number) { out->set_end_float(number); },
      [&] { return out->mutable_end_vector(); });
  out->set_bias(in.bias());
  out->set_gain(in.gain());
  if (in.has_duration()) {
    out->set_duration(in.duration());
  }
}

void Describe(const players::CameraLag& in, engine::CameraController& message) {
  message.set_operation(engine::CAMERA_OPERATION_LAG);
  auto* out = message.mutable_lag();
  out->set_min_duration(in.min_duration());
  out->set_lag_time(in.lag_time());
  out->set_max_speed(in.max_speed());
  out->set_spring_strength(in.spring_strength());
  if (in.has_keep_target_on_screen()) {
    out->set_increase_spring_strength_to_keep_target_on_screen(in.keep_target_on_screen());
  }
}

// SetMotion writes the motion a mod chose, and refuses a request without one.
std::expected<void, std::string> SetMotion(const players::CameraMotion& motion,
                                           engine::CameraController& message) {
  switch (motion.motion_case()) {
    case players::CameraMotion::kHold:
      Describe(motion.hold(), message);
      return {};
    case players::CameraMotion::kApproach:
      Describe(motion.approach(), message);
      return {};
    case players::CameraMotion::kSpring:
      Describe(motion.spring(), message);
      return {};
    case players::CameraMotion::kLerp:
      Describe(motion.lerp(), message);
      return {};
    case players::CameraMotion::kLag:
      Describe(motion.lag(), message);
      return {};
    case players::CameraMotion::MOTION_NOT_SET:
      break;
  }
  return std::unexpected("the camera operation has no motion");
}

}  // namespace

std::expected<void, std::string> Camera::MoveCamera(const players::CameraOptions& request) {
  // Resolve the messages and the game's param.
  auto messages = services_.Messages();
  if (!messages) {
    return std::unexpected(messages.error());
  }
  const auto param = static_cast<size_t>(request.param());
  if (param >= kCameraParams.size()) {
    return std::unexpected("the camera param is unknown");
  }

  // Describe the operation.
  engine::CameraController message;
  message.set_action(engine::CAMERA_ACTION_ADD_OP);
  message.set_param(kCameraParams[param]);
  if (auto motion = SetMotion(request.motion(), message); !motion) {
    return motion;
  }

  // Apply its context, timing and sharing options.
  message.set_context_symbol_id(ContextId(request.context()));
  message.set_delay(request.delay());
  message.set_relative_values(request.relative());
  if (request.has_priority()) {
    message.set_priority(request.priority());
  }
  if (request.shared()) {
    message.set_param_mode(engine::CAMERA_PARAM_MODE_ALLOW_IN_MULTIPLE_CONTEXTS);
  }

  // Aim it at the named hero, or the player's own; the client drops an
  // operation that names no hero.
  uint32_t target = request.target();
  if (request.has_target()) {
    if (auto entity = LiveEntity(target); !entity) {
      return std::unexpected(entity.error());
    }
  } else {
    auto sample = players_.Live(request.player());
    if (!sample) {
      return std::unexpected(sample.error());
    }
    target = sample->pawn_handle;
  }
  message.set_target_pawn(NetworkedHandle(target));
  return (*messages)->CameraController(request.player(), message);
}

std::expected<void, std::string> Camera::ClearCamera(const players::ClearCameraRequest& request) {
  // Resolve the message sender.
  auto messages = services_.Messages();
  if (!messages) {
    return std::unexpected(messages.error());
  }

  // Clear the named context, or everything.
  engine::CameraController message;
  if (request.has_context()) {
    message.set_action(engine::CAMERA_ACTION_CLEAR_OPS_FOR_CONTEXT);
    message.set_param(engine::CAMERA_PARAM_CLEAR_ALL_OPS_FOR_CONTEXT);
    message.set_context_symbol_id(ContextId(request.context()));
  } else {
    message.set_action(engine::CAMERA_ACTION_CLEAR_ALL_OPS);
    message.set_param(engine::CAMERA_PARAM_CLEAR_ALL_OPS);
  }

  // Name the player's hero; the client drops a message that names none.
  auto sample = players_.Live(request.player());
  if (!sample) {
    return std::unexpected(sample.error());
  }
  message.set_target_pawn(NetworkedHandle(sample->pawn_handle));
  return (*messages)->CameraController(request.player(), message);
}

}  // namespace modlock::wasm
