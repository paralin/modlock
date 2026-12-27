#pragma once

#include <array>
#include <cmath>
#include <expected>
#include <numbers>
#include <optional>
#include <string>

#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/hero_definitions.h"
#include "modlock/gameinterop/native_memory.h"
#include "src/geometry/geometry.pb.h"

// Helpers the translation units of Game and GameServices share.
namespace modlock::wasm {

// kMaxChanges bounds the button changes, and separately the launches, one
// mod has not yet received.
inline constexpr size_t kMaxChanges = 256;

// kNonfinite is why a call moves nothing when it is given NaN or infinity, which
// the engine would take as a place or a speed.
inline constexpr char kNonfinite[] = "a move needs finite numbers";

inline std::array<float, 3> Floats(const geometry::Vec3& vector) {
  return {static_cast<float>(vector.x()), static_cast<float>(vector.y()),
          static_cast<float>(vector.z())};
}

inline std::array<float, 3> Floats(const geometry::EulerAngles& angles) {
  return {static_cast<float>(angles.pitch()), static_cast<float>(angles.yaw()),
          static_cast<float>(angles.roll())};
}

// Forward returns the unit vector angles face, as the game derives it:
// pitch and yaw in degrees, pitch positive downward, roll ignored.
inline std::array<float, 3> Forward(const geometry::EulerAngles& angles) {
  const float pitch = static_cast<float>(angles.pitch()) * std::numbers::pi_v<float> / 180;
  const float yaw = static_cast<float>(angles.yaw()) * std::numbers::pi_v<float> / 180;
  return {std::cos(pitch) * std::cos(yaw), std::cos(pitch) * std::sin(yaw), -std::sin(pitch)};
}

inline void SetAngles(geometry::EulerAngles* out, const std::array<float, 3>& angles) {
  out->set_pitch(angles[0]);
  out->set_yaw(angles[1]);
  out->set_roll(angles[2]);
}

inline void SetVector(geometry::Vec3* out, const std::array<float, 3>& vector) {
  out->set_x(vector[0]);
  out->set_y(vector[1]);
  out->set_z(vector[2]);
}

// HitEntity is what a trace or impact reports as struck: the entity's handle,
// or zero for the world, entity index 0, and for nothing.
inline uint32_t HitEntity(const std::optional<uint32_t>& handle) {
  return handle && gameinterop::EntityIndexOf(*handle) != 0 ? *handle : 0;
}

// kMaxList bounds the elements of a list field the host reads or grows to, so
// a list the game has not initialized cannot size a huge copy.
inline constexpr int32_t kMaxList = 1 << 20;

// ListHeader is the layout of a list field: a CUtlVector, which the game's
// networked lists share. The elements are an array of capacity entries.
struct ListHeader {
  int32_t size;
  int32_t padding;
  void* elements;
  int32_t capacity;
  int32_t grow;
};

static_assert(sizeof(ListHeader) == 24);

// ReadList copies the header of the list field at address.
inline std::expected<ListHeader, std::string> ReadList(const unsigned char* address) {
  ListHeader list;
  if (!gameinterop::ReadNative(address, &list, sizeof(list))) {
    return std::unexpected("cannot read the list");
  }
  if (list.size < 0 || list.size > list.capacity || list.capacity > kMaxList) {
    return std::unexpected("the list is not initialized");
  }
  return list;
}

// LiveEntity resolves a handle to its live entity in system, the loaded
// world's entity list or why there is none.
inline std::expected<void*, std::string> LiveEntity(const std::expected<void*, std::string>& system,
                                                    uint32_t handle) {
  if (!system) {
    return std::unexpected(system.error());
  }
  auto* entity = gameinterop::EntityInstance(*system, handle);
  if (entity == nullptr) {
    return std::unexpected("no live entity has that handle");
  }
  return entity;
}

// LiveEntity resolves a handle to its live entity in the loaded world.
inline std::expected<void*, std::string> LiveEntity(uint32_t handle) {
  return LiveEntity(gameinterop::ResolveLiveEntitySystem(), handle);
}

// FindHero resolves a request's hero by its identifier or its name.
template <typename Request>
std::expected<gameinterop::HeroDefinition, std::string> FindHero(
    const gameinterop::HeroDefinitions& heroes, const Request& request) {
  if (request.hero_case() == Request::kHeroId) {
    return heroes.Find(request.hero_id());
  }
  return heroes.Find(request.hero_name());
}

}  // namespace modlock::wasm
