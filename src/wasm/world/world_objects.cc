#include <array>
#include <bit>
#include <cstdint>
#include <expected>
#include <memory>
#include <optional>
#include <string>
#include <utility>
#include <variant>

#include "wasm/game/game.h"
#include "wasm/game/game_internal.h"
#include "wasm/world/world.h"

namespace modlock::wasm {

template <typename Wrapper>
std::expected<objects::ObjectResponse, std::string> World::Keep(std::unique_ptr<Wrapper> object) {
  // The mod names the object by the handle its entity has now.
  const auto handle = object->Handle();
  if (!handle) {
    return std::unexpected("the object did not survive its spawn");
  }
  placed_.insert_or_assign(*handle, std::move(object));
  objects::ObjectResponse response;
  response.set_object(*handle);
  return response;
}

std::expected<World::Placed*, std::string> World::Object(uint32_t handle) {
  const auto found = placed_.find(handle);
  if (found == placed_.end() || std::holds_alternative<Plain>(found->second) ||
      std::holds_alternative<Unit>(found->second)) {
    return std::unexpected("no object has that identifier");
  }
  return &found->second;
}

std::expected<objects::ObjectResponse, std::string> World::CreateModel(
    const objects::ModelOptions& request) {
  // Resolve the effect factory.
  auto effects = services_.Effects();
  if (!effects) {
    return std::unexpected(effects.error());
  }

  // Create the model and keep it as the mod's own.
  render::WorldModelSettings settings{
      .resource = WithAddon(request.resource()),
      .origin = request.position(),
      .angles = Floats(request.facing()),
      .scale = request.scale() == 0 ? 1 : request.scale(),
      // The factory reads red from the low byte, as 0xAABBGGRR.
      .color_rgba = request.color() == 0 ? UINT32_MAX : std::byteswap(request.color()),
      .glow = request.glow(),
      .solid = request.solid(),
  };
  auto model = (*effects)->CreateModel(settings);
  if (!model) {
    return std::unexpected(model.error());
  }
  return Keep(std::move(*model));
}

std::expected<objects::ObjectResponse, std::string> World::CreateText(
    const objects::TextOptions& request) {
  // Resolve the text factory.
  auto text = services_.Text();
  if (!text) {
    return std::unexpected(text.error());
  }

  // Create the text and keep it as the mod's own.
  render::WorldTextStyle style{
      .font_size = request.font_size() == 0 ? 100 : request.font_size(),
      // The entity takes its color as 0xAABBGGRR.
      .color_abgr = request.color() == 0 ? UINT32_MAX : std::byteswap(request.color()),
      .face_camera = request.face_camera(),
      .scale = request.scale() == 0 ? 1 : request.scale(),
      .justify_horizontal = static_cast<std::uint32_t>(request.align()),
      .justify_vertical = static_cast<std::uint32_t>(request.vertical_align()),
  };
  auto entity = (*text)->Create(request.text(), request.position(), request.facing(), style);
  if (!entity) {
    return std::unexpected(entity.error());
  }
  return Keep(std::move(*entity));
}

std::expected<objects::ObjectResponse, std::string> World::CreateParticle(
    const objects::ParticleOptions& request) {
  // Resolve the effects service.
  auto effects = services_.Effects();
  if (!effects) {
    return std::unexpected(effects.error());
  }

  // Describe the particle with its optional tint, data, anchors and parent.
  render::ParticleSettings settings{
      .resource = WithAddon(request.resource()),
      .origin = request.position(),
      .angles = Floats(request.facing()),
      .start_active = !request.inactive(),
  };
  if (request.color() != 0) {
    // The particle takes its color as 0xAABBGGRR.
    settings.tint = render::ParticleTint{.rgba = std::byteswap(request.color()),
                                         .control_point = request.tint_point()};
  }
  if (request.has_point()) {
    settings.data = render::ParticleData{.control_point = request.point().index(),
                                         .value = Floats(request.point().position())};
  }
  for (const auto& anchor : request.anchors()) {
    settings.control_points.emplace_back(anchor.index(), anchor.entity());
  }
  if (request.parent() != 0) {
    settings.parent = request.parent();
  }

  // Create the particle and keep it.
  auto particle = (*effects)->CreateParticle(settings);
  if (!particle) {
    return std::unexpected(particle.error());
  }
  return Keep(Effect(std::move(*particle)));
}

std::expected<objects::ObjectResponse, std::string> World::CreateFog(
    const objects::FogOptions& request) {
  // kDrawDistance reaches the far edges of the largest map.
  constexpr float kDrawDistance = 16384;
  auto effects = services_.Effects();
  if (!effects) {
    return std::unexpected(effects.error());
  }

  // Create the map's fog controller once.
  if (!fog_) {
    auto controller = (*effects)->CreateFogController(request.position(), kDrawDistance);
    if (!controller) {
      return std::unexpected(controller.error());
    }
    fog_ = std::move(*controller);
  }

  // Create the fog volume with the color's tint.
  const uint32_t color = request.color();
  const std::array<uint8_t, 3> tint{static_cast<uint8_t>(color >> 24),
                                    static_cast<uint8_t>(color >> 16),
                                    static_cast<uint8_t>(color >> 8)};
  auto volume = (*effects)->CreateFogVolume(request.position(), Floats(request.facing()),
                                            Floats(request.mins()), Floats(request.maxs()),
                                            request.strength(), tint);
  if (!volume) {
    return std::unexpected(volume.error());
  }
  return Keep(std::move(*volume));
}

std::expected<void, std::string> World::SetText(const objects::SetTextRequest& request) {
  // Find the object and check it is text.
  const auto object = Object(request.object());
  if (!object) {
    return std::unexpected(object.error());
  }
  auto* label = std::get_if<Label>(*object);
  if (label == nullptr) {
    return std::unexpected("the object is not text");
  }

  // Replace the words. A text that refuses new ones, or is gone, is built
  // again as a new entity, which takes over its limits.
  const auto before = (*label)->Handle();
  (*label)->SetMessage(request.text());
  if (const auto after = (*label)->Handle(); after && after != before) {
    visibility_.Replace(request.object(), *after);
  }
  return {};
}

std::expected<void, std::string> World::MoveObject(const objects::MoveObjectRequest& request) {
  // Find the object.
  const auto object = Object(request.object());
  if (!object) {
    return std::unexpected(object.error());
  }

  // This call turns a text to zero angles when the request has none; every
  // other object keeps its own.
  Pose pose{.position = request.position(), .facing = {}, .velocity = {}};
  if (request.has_facing() || std::holds_alternative<Label>(**object)) {
    pose.facing = request.facing();
  }

  // An object that is gone stays gone, which this call does not report.
  const auto dropped = DropNonfinite(pose);
  const auto moved = Move(request.object(), pose);
  if (!moved) {
    return std::unexpected(moved.error());
  }
  if (*moved) {
    WarnDropped("MoveObject", dropped);
  }
  return {};
}

std::expected<void, std::string> World::SetObjectHidden(
    const objects::SetObjectHiddenRequest& request) {
  if (auto object = Object(request.object()); !object) {
    return std::unexpected(object.error());
  }
  return SetHidden(request.object(), request.player(), request.hidden());
}

std::expected<void, std::string> World::ShowObjectOnlyTo(
    const objects::ShowObjectOnlyToRequest& request) {
  if (auto object = Object(request.object()); !object) {
    return std::unexpected(object.error());
  }
  return ShowOnlyTo(request.object(), request.players());
}

std::expected<void, std::string> World::ShowObjectToAll(const objects::ObjectRequest& request) {
  if (auto object = Object(request.object()); !object) {
    return std::unexpected(object.error());
  }
  return ShowToAll(request.object());
}

std::expected<void, std::string> World::RemoveObject(const objects::ObjectRequest& request) {
  if (auto object = Object(request.object()); !object) {
    return std::unexpected(object.error());
  }
  if (auto removed = Remove(request.object()); !removed) {
    return std::unexpected(removed.error());
  }
  return {};
}

std::expected<entities::EntityResponse, std::string> World::ObjectEntity(
    const objects::ObjectRequest& request) {
  // Find the object and check it is a model, particle or fog box.
  const auto object = Object(request.object());
  if (!object) {
    return std::unexpected(object.error());
  }
  const auto* effect = std::get_if<Effect>(*object);
  if (effect == nullptr) {
    return std::unexpected("the object is text, which has no entity");
  }

  // Answer its live entity.
  auto handle = (*effect)->Handle();
  if (!handle) {
    return std::unexpected("the object is no longer live");
  }
  entities::EntityResponse response;
  response.set_entity(*handle);
  return response;
}

}  // namespace modlock::wasm
