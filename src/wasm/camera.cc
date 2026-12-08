//go:build deps_only

#include "wasm/camera.h"

#include <array>
#include <iostream>
#include <optional>
#include <string_view>

#include "modlock/gameinterop/connection_tracker.h"
#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/native_memory.h"
#include "modlock/gameinterop/native_user_messages.h"
#include "src/gameinterop/engine/camera.pb.h"
#include "wasm/game.h"
#include "wasm/game_internal.h"

namespace modlock::wasm {

Camera::Camera(GameServices& services, Roster& players, World& world, ModifierHolds& modifiers)
    : services_(services), players_(players), world_(world), modifiers_(modifiers) {
  services_.CameraSources().Add(this);
}

Camera::~Camera() {
  services_.CameraSources().Remove(this);
}

std::optional<int32_t> Camera::WatchedSlot(int32_t slot) const {
  const auto watched = watched_.find(slot);
  if (watched == watched_.end()) {
    return std::nullopt;
  }
  return players_.Observer().SlotOfPawn(watched->second);
}

std::optional<std::array<float, 3>> Camera::ViewOrigin(int32_t slot) const {
  if (!gameinterop::IsPlayerSlot(slot) || !views_[slot]) {
    return std::nullopt;
  }
  return views_[slot]->origin;
}

void Camera::Frame() {
  for (int32_t slot = 0; slot < gameinterop::kMaxPlayerSlots; ++slot) {
    // A camera whose entity the mod or the world removed closes.
    const auto& view = views_[slot];
    if (!view) {
      continue;
    }
    if (!LiveEntity(view->camera) || (view->lead && !LiveEntity(*view->lead))) {
      Close(slot);
      continue;
    }

    // The override freezes the hero's movement each time it attaches, as
    // after a respawn, so a camera that keeps the controls clears it again.
    if (view->keep_controls) {
      FreezeControls(slot, false);
    }
  }
}

void Camera::WorldEnding() {
  // The engine frees the cameras with the world, and the holds end with it.
  views_.fill(std::nullopt);
}

void Camera::Leave(int32_t slot) {
  Close(slot);
  watched_.erase(slot);
}

void Camera::Clear() {
  // Close every entity camera.
  for (int32_t slot = 0; slot < gameinterop::kMaxPlayerSlots; ++slot) {
    Close(slot);
  }

  // Return every watching player's camera to their hero.
  for (const auto slot : players_.Observer().WatchingSlots()) {
    players::PlayerRequest request;
    request.set_player(slot);
    static_cast<void>(Unwatch(request));
  }
  watched_.clear();
}

std::expected<void, std::string> Camera::Spectate(const players::PlayerRequest& request) {
  // Resolve the selection service and the player in that slot.
  auto selection = services_.Selection();
  if (!selection) {
    return std::unexpected(selection.error());
  }
  const auto state = gameinterop::ConnectionTracker::StateForSlot(request.player());
  if (!state.occupied) {
    return std::unexpected("no player is in that slot");
  }

  watched_.erase(request.player());
  auto selected = players_.Observer().SelectPlayer(request.player(), state.xuid, state.generation,
                                                   1, nullptr, **selection);
  if (!selected) {
    return selected;
  }
  Close(request.player());
  return {};
}

// The observer modes of ObserverMode_t that a camera here uses.
constexpr uint8_t kObserveInEye = 2;
constexpr uint8_t kObserveChase = 3;
constexpr uint8_t kObserveRoaming = 4;

std::expected<void*, std::string> Camera::ObserveFrom(int32_t slot, uint8_t mode, uint32_t target) {
  // Find the camera pawn of the player's slot.
  auto selection = services_.Selection();
  if (!selection) {
    return std::unexpected(selection.error());
  }
  auto pawn = players_.Observer().CameraPawnForSlot(slot, **selection);
  if (!pawn) {
    return std::unexpected(pawn.error());
  }

  // Read the pawn's observer services.
  auto services = services_.Field("CBasePlayerPawn", "m_pObserverServices");
  if (!services) {
    return std::unexpected(services.error());
  }
  unsigned char* observer = nullptr;
  if (!gameinterop::ReadNative(static_cast<unsigned char*>(*pawn) + services->offset, &observer,
                               sizeof(observer)) ||
      observer == nullptr) {
    return std::unexpected("the player's camera has no observer services");
  }

  // Resolve the observer target and mode fields.
  auto target_field = services_.Field("CPlayer_ObserverServices", "m_hObserverTarget");
  if (!target_field) {
    return std::unexpected(target_field.error());
  }
  auto mode_field = services_.Field("CPlayer_ObserverServices", "m_iObserverMode");
  if (!mode_field) {
    return std::unexpected(mode_field.error());
  }

  // Set the mode and target, and replicate them. A watch repeats every frame,
  // so a camera already aimed this way sends nothing.
  uint32_t aimed = 0;
  uint8_t observing = 0;
  if (gameinterop::ReadNative(observer + target_field->offset, &aimed, sizeof(aimed)) &&
      gameinterop::ReadNative(observer + mode_field->offset, &observing, sizeof(observing)) &&
      aimed == target && observing == mode) {
    return *pawn;
  }
  if (!gameinterop::WriteNative(observer + target_field->offset, &target, sizeof(target)) ||
      !gameinterop::WriteNative(observer + mode_field->offset, &mode, sizeof(mode))) {
    return std::unexpected("cannot aim the spectator's camera");
  }
  if (!gameinterop::NotifyEntityStateChanged(*pawn)) {
    return std::unexpected("cannot replicate the spectator's camera");
  }
  return *pawn;
}

std::expected<void, std::string> Camera::Watch(const players::WatchRequest& request) {
  // Follow the target in its own view or from behind it.
  if (auto target = LiveEntity(request.target()); !target) {
    return std::unexpected(target.error());
  }
  const auto mode = request.chase() ? kObserveChase : kObserveInEye;
  if (auto camera = ObserveFrom(request.player(), mode, request.target()); !camera) {
    return std::unexpected(camera.error());
  }
  Close(request.player());
  watched_[request.player()] = request.target();
  return {};
}

std::expected<void, std::string> Camera::FreeCamera(const players::FreeCameraRequest& request) {
  // Resolve the teleport that also turns the client's camera.
  auto teleport = services_.Teleport();
  if (!teleport) {
    return std::unexpected(teleport.error());
  }

  // Roam with no target, then place the camera at the requested pose.
  watched_.erase(request.player());
  auto camera = ObserveFrom(request.player(), kObserveRoaming, gameinterop::kInvalidEHandleIndex);
  if (!camera) {
    return std::unexpected(camera.error());
  }
  const auto position = Floats(request.position());
  const auto facing = Floats(request.facing());
  (*teleport)(nullptr, *camera, position.data(), facing.data());
  Close(request.player());
  return {};
}

std::expected<void, std::string> Camera::Unwatch(const players::PlayerRequest& request) {
  return LeaveView(request.player());
}

std::expected<void, std::string> Camera::LeaveView(int32_t slot) {
  Close(slot);
  return ReturnToHero(slot);
}

std::expected<void, std::string> Camera::ReturnToHero(int32_t slot) {
  // Forget a watch, and return a camera bound in place of the hero to it.
  watched_.erase(slot);
  auto selection = services_.Selection();
  if (!selection) {
    return std::unexpected(selection.error());
  }
  auto camera = players_.Observer().ReturnToHero(slot, **selection);
  if (!camera) {
    return std::unexpected(camera.error());
  }
  if (!*camera) {
    return {};
  }

  // Remove the camera entity the player watched through.
  auto world = world_.Entities();
  if (!world) {
    return std::unexpected(world.error());
  }
  static_cast<void>((*world)->RemoveEntity(*camera));
  return {};
}

namespace {

// The stock modifier whose client handler routes the local player's view
// through the C_PointCamera named pre_intro_camera, for its first moments
// with no blend, and then intro_camera, while the player keeps their living
// hero. Its removal adds the exit modifier, which blends the view back.
constexpr std::string_view kOverride = "modifier_citadel_hideout_intro";
constexpr std::string_view kOverrideExit = "modifier_citadel_hideout_intro_exit";
constexpr std::string_view kCameraName = "intro_camera";
constexpr std::string_view kLeadName = "pre_intro_camera";

// kAtControls is FL_ATCONTROLS, bit 6 of CBaseEntity.m_fFlags, which the
// override sets on the hero as it attaches so SetupMove drops the movement
// axes.
constexpr uint32_t kAtControls = 0x40;

// AddKey adds one spawn key value, which set fills.
template <typename Set>
entities::KeyValue* AddKey(entities::EntityOptions& options, std::string_view key, Set set) {
  auto* entry = options.add_key_values();
  entry->set_key(std::string(key));
  set(*entry->mutable_value());
  return entry;
}

}  // namespace

std::expected<uint32_t, std::string> Camera::CreateCamera(
    const players::EntityCameraRequest& request, std::string_view name) {
  // Describe a point_camera at the pose, sent to its client whatever the
  // game's own rule, which sends no entity without a model.
  entities::EntityOptions options;
  options.set_designer_name("point_camera");
  *options.mutable_position() = request.position();
  *options.mutable_facing() = request.facing();
  options.set_transmit_always(true);
  AddKey(options, "targetname", [&](auto& value) { value.set_text(std::string(name)); });
  AddKey(options, "FOV",
         [&](auto& value) { value.set_number(request.has_fov() ? request.fov() : 90); });
  AddKey(options, "UseScreenAspectRatio", [](auto& value) { value.set_boolean(true); });
  AddKey(options, "align_with_parent", [](auto& value) { value.set_boolean(false); });
  if (request.has_z_near()) {
    AddKey(options, "zNear", [&](auto& value) { value.set_number(request.z_near()); });
  }
  if (request.has_z_far()) {
    AddKey(options, "zFar", [&](auto& value) { value.set_number(request.z_far()); });
  }

  // Create it, and send it to the player alone.
  auto created = world_.CreateEntity(options);
  if (!created) {
    return std::unexpected(created.error());
  }
  entities::ShowEntityOnlyToRequest audience;
  audience.set_entity(created->entity());
  audience.add_players(request.player());
  if (auto shown = world_.ShowEntityOnlyTo(audience); !shown) {
    entities::EntityRequest removal;
    removal.set_entity(created->entity());
    static_cast<void>(world_.RemoveEntity(removal));
    return std::unexpected(shown.error());
  }
  return created->entity();
}

std::expected<std::optional<uint32_t>, std::string> Camera::Hold(int32_t slot, uint32_t pawn) {
  // The player hold survives respawns, but takes an ability the hero owns,
  // which a hero that just spawned may not have yet.
  abilities::HoldModifierRequest player;
  player.set_player(slot);
  player.set_modifier(std::string(kOverride));
  if (modifiers_.HoldModifier(player)) {
    return std::nullopt;
  }

  // The hero's own hold needs none.
  abilities::HoldEntityModifierRequest hero;
  hero.set_entity(pawn);
  hero.set_modifier(std::string(kOverride));
  if (auto held = modifiers_.HoldEntityModifier(hero); !held) {
    return std::unexpected(held.error());
  }
  return pawn;
}

std::expected<void, std::string> Camera::Place(EntityView& view, const geometry::Vec3* position,
                                               const geometry::EulerAngles* facing,
                                               std::optional<float> fov) {
  // Move the camera, and the lead camera with it through the opening. Prefer
  // continuous motion setters (SetAbsOrigin/SetAbsAngles) over TeleportEntity
  // so moving an open camera every tick does not reset client-side
  // interpolation.
  if (position || facing) {
    if (auto motion = services_.Motion();
        motion && (*motion)->set_origin && (*motion)->set_angles) {
      const auto pos = position ? std::optional(Floats(*position)) : std::nullopt;
      const auto ang = facing ? std::optional(Floats(*facing)) : std::nullopt;
      auto move_smooth = [&](uint32_t handle) -> std::expected<void, std::string> {
        auto entity = LiveEntity(handle);
        if (!entity) {
          return std::unexpected(entity.error());
        }
        if (ang) {
          (*motion)->set_angles(*entity, ang->data());
        }
        if (pos) {
          (*motion)->set_origin(*entity, pos->data());
        }
        return {};
      };
      if (auto moved = move_smooth(view.camera); !moved) {
        return moved;
      }
      if (pos) {
        view.origin = *pos;
      }
      if (view.lead) {
        static_cast<void>(move_smooth(*view.lead));
      }
    } else {
      entities::MoveEntityRequest move;
      if (position) {
        *move.mutable_position() = *position;
      }
      if (facing) {
        *move.mutable_facing() = *facing;
      }
      move.set_entity(view.camera);
      if (auto moved = world_.MoveEntity(move); !moved) {
        return moved;
      }
      if (position) {
        view.origin = Floats(*position);
      }
      if (view.lead) {
        move.set_entity(*view.lead);
        static_cast<void>(world_.MoveEntity(move));
      }
    }
  }
  if (!fov) {
    return {};
  }

  // Write the field of view of both, and replicate it.
  auto field = services_.Field("CPointCamera", "m_FOV");
  if (!field) {
    return std::unexpected(field.error());
  }
  for (const auto handle : {std::optional(view.camera), view.lead}) {
    auto entity = handle ? LiveEntity(*handle) : std::unexpected(std::string());
    if (!entity) {
      continue;
    }
    if (!gameinterop::WriteNative(static_cast<unsigned char*>(*entity) + field->offset, &*fov,
                                  sizeof(*fov)) ||
        !gameinterop::NotifyEntityStateChanged(*entity)) {
      return std::unexpected("cannot set the camera's field of view");
    }
  }
  return {};
}

void Camera::FreezeControls(int32_t slot, bool freeze) {
  // Read the hero's flags.
  auto pawn = players_.LivePawn(slot);
  auto field = services_.Field("CBaseEntity", "m_fFlags");
  if (!pawn || !field) {
    return;
  }
  auto* flags = static_cast<unsigned char*>(*pawn) + field->offset;
  uint32_t value = 0;
  if (!gameinterop::ReadNative(flags, &value, sizeof(value)) ||
      ((value & kAtControls) != 0) == freeze) {
    return;
  }

  // Set or clear the freeze; while it is clear, SetupMove copies the
  // movement axes.
  value ^= kAtControls;
  if (gameinterop::WriteNative(flags, &value, sizeof(value))) {
    static_cast<void>(gameinterop::NotifyEntityStateChanged(*pawn));
  }
}

void Camera::Close(int32_t slot) {
  if (!gameinterop::IsPlayerSlot(slot) || !views_[slot]) {
    return;
  }
  const EntityView view = *views_[slot];
  views_[slot].reset();

  // Release the hold that carried the override.
  if (view.held_pawn) {
    abilities::HoldEntityModifierRequest hero;
    hero.set_entity(*view.held_pawn);
    hero.set_modifier(std::string(kOverride));
    hero.set_active(false);
    static_cast<void>(modifiers_.HoldEntityModifier(hero));
  } else {
    abilities::HoldModifierRequest player;
    player.set_player(slot);
    player.set_modifier(std::string(kOverride));
    player.set_active(false);
    static_cast<void>(modifiers_.HoldModifier(player));
  }

  // Take the override, and the exit blend its removal adds, off the hero, so
  // the view returns to the hero at once.
  if (auto sample = players_.Live(slot)) {
    for (const auto modifier : {kOverride, kOverrideExit}) {
      entities::FireInputRequest removal;
      removal.set_entity(sample->pawn_handle);
      removal.set_input("RemoveModifier");
      removal.mutable_value()->set_text(std::string(modifier));
      static_cast<void>(world_.FireInput(removal));
    }
  }

  RemoveCameras(view);
}

void Camera::RemoveCameras(const EntityView& view) {
  for (const auto handle : {std::optional(view.camera), view.lead}) {
    if (handle) {
      entities::EntityRequest removal;
      removal.set_entity(*handle);
      static_cast<void>(world_.RemoveEntity(removal));
    }
  }
}

std::expected<entities::EntityResponse, std::string> Camera::OpenEntityCamera(
    const players::EntityCameraRequest& request) {
  // The override sits on the player's hero.
  const int32_t slot = request.player();
  if (!gameinterop::IsPlayerSlot(slot)) {
    return std::unexpected("no player is in that slot");
  }
  auto sample = players_.Live(slot);
  if (!sample) {
    return std::unexpected(sample.error());
  }

  // Over an open camera that still has its entities, move it.
  entities::EntityResponse response;
  if (auto& open = views_[slot];
      open && LiveEntity(open->camera) && (!open->lead || LiveEntity(*open->lead))) {
    const std::optional<float> fov =
        request.has_fov() ? std::optional(request.fov()) : std::nullopt;
    if (auto placed = Place(*open, &request.position(), &request.facing(), fov); !placed) {
      return std::unexpected(placed.error());
    }
    // A camera that stops keeping the controls freezes the hero again, as
    // the override did when it attached.
    if (open->keep_controls != request.keep_controls()) {
      open->keep_controls = request.keep_controls();
      FreezeControls(slot, !open->keep_controls);
    }
    response.set_entity(open->camera);
    return response;
  }

  // Close a camera that lost an entity, then create the camera and, for a
  // cut, the lead camera.
  Close(slot);
  EntityView view;
  view.origin = Floats(request.position());
  view.keep_controls = request.keep_controls();
  auto camera = CreateCamera(request, kCameraName);
  if (!camera) {
    return std::unexpected(camera.error());
  }
  view.camera = *camera;
  if (!request.blend()) {
    auto lead = CreateCamera(request, kLeadName);
    if (!lead) {
      RemoveCameras(view);
      return std::unexpected(lead.error());
    }
    view.lead = *lead;
  }

  // Hold the override, then leave the view the player had for their hero,
  // which now renders through the camera.
  auto held = Hold(slot, sample->pawn_handle);
  if (!held) {
    RemoveCameras(view);
    return std::unexpected(held.error());
  }
  view.held_pawn = *held;
  views_[slot] = view;
  if (auto returned = ReturnToHero(slot); !returned) {
    Close(slot);
    return std::unexpected(returned.error());
  }
  if (view.keep_controls) {
    FreezeControls(slot, false);
  }

  // Move where the engine tests the player's visibility to the camera. A
  // camera without it still renders; the player then receives what their
  // hero sees.
  auto controller = players_.Observer().ControllerOfSlot(slot);
  auto origins = controller ? services_.ViewOrigins(controller->first)
                            : std::expected<void, std::string>(std::unexpected(controller.error()));
  if (!origins) {
    std::cerr << "entity camera visibility: " << origins.error() << '\n';
  }
  response.set_entity(view.camera);
  return response;
}

std::expected<void, std::string> Camera::MoveEntityCamera(
    const players::MoveEntityCameraRequest& request) {
  const int32_t slot = request.player();
  if (!gameinterop::IsPlayerSlot(slot) || !views_[slot]) {
    return std::unexpected("the player has no entity camera open");
  }
  const std::optional<float> fov = request.has_fov() ? std::optional(request.fov()) : std::nullopt;
  return Place(*views_[slot], request.has_position() ? &request.position() : nullptr,
               request.has_facing() ? &request.facing() : nullptr, fov);
}

namespace {

namespace engine = gameinterop::engine;

// kCameraParams maps each CameraParam, in order, to the game's param.
constexpr std::array kCameraParams = {
    engine::CAMERA_PARAM_DISTANCE,        engine::CAMERA_PARAM_FOV,
    engine::CAMERA_PARAM_TARGET_POSITION, engine::CAMERA_PARAM_VERT_OFFSET,
    engine::CAMERA_PARAM_HORIZ_OFFSET,
};

// NetworkedHandle packs an entity handle as the game sends one in a message:
// the index in the low 14 bits and the low 10 serial bits above it.
constexpr uint32_t NetworkedHandle(uint32_t handle) {
  const uint32_t serial = (handle >> gameinterop::kSerialShift) & 0x3FF;
  return (gameinterop::EntityIndexOf(handle) & 0x3FFF) | (serial << 14);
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

// SetMotion writes a camera motion as the message's operation and its fields.
// Fields a mod omits stay unset, so the game's defaults apply.
std::expected<void, std::string> SetMotion(const players::CameraMotion& motion,
                                           engine::CameraController& message) {
  switch (motion.motion_case()) {
    case players::CameraMotion::kHold:
      message.set_operation(engine::CAMERA_OPERATION_MAINTAIN);
      message.mutable_maintain()->set_duration(motion.hold().duration());
      return {};
    case players::CameraMotion::kApproach: {
      const auto& in = motion.approach();
      auto* out = message.mutable_approach();
      message.set_operation(engine::CAMERA_OPERATION_APPROACH);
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
      return {};
    }
    case players::CameraMotion::kSpring: {
      const auto& in = motion.spring();
      auto* out = message.mutable_spring();
      message.set_operation(engine::CAMERA_OPERATION_SPRING);
      SetValue(
          in.value(), [&](float number) { out->set_target_float(number); },
          [&] { return out->mutable_target_vector(); });
      if (in.has_strength()) {
        out->set_spring_strength(in.strength());
      }
      out->set_min_speed(in.min_speed());
      out->set_max_duration(in.max_duration());
      return {};
    }
    case players::CameraMotion::kLerp: {
      const auto& in = motion.lerp();
      auto* out = message.mutable_lerp();
      message.set_operation(engine::CAMERA_OPERATION_LERP);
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
      return {};
    }
    case players::CameraMotion::kLag: {
      const auto& in = motion.lag();
      auto* out = message.mutable_lag();
      message.set_operation(engine::CAMERA_OPERATION_LAG);
      out->set_min_duration(in.min_duration());
      out->set_lag_time(in.lag_time());
      out->set_max_speed(in.max_speed());
      out->set_spring_strength(in.spring_strength());
      if (in.has_keep_target_on_screen()) {
        out->set_increase_spring_strength_to_keep_target_on_screen(in.keep_target_on_screen());
      }
      return {};
    }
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
