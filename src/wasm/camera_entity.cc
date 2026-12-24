//go:build deps_only

#include <array>
#include <iostream>
#include <optional>
#include <string_view>

#include "modlock/gameinterop/connection_tracker.h"
#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/native_memory.h"
#include "wasm/camera.h"
#include "wasm/game.h"
#include "wasm/game_internal.h"

namespace modlock::wasm {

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

}  // namespace modlock::wasm
