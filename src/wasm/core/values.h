#pragma once

#include <array>
#include <cmath>
#include <expected>
#include <numbers>
#include <optional>
#include <string>
#include <type_traits>
#include <utility>

#include "gameinterop/memory_access.h"
#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/hero_definitions.h"
#include "modlock/gameinterop/native_memory.h"
#include "src/wasm/wasm.pb.h"
#include "try.h"

// Conversions between the wire's values and the game's, and the lookups the
// game's modules share.
namespace modlock::wasm {

using gameinterop::ReadAt;
using gameinterop::WriteAt;

// TryRead copies the field offset bytes into object to out, and reports
// whether that memory is readable.
template <typename T>
bool TryRead(const void* object, size_t offset, T& out) {
  static_assert(std::is_trivially_copyable_v<T>);
  return gameinterop::ReadNative(static_cast<const unsigned char*>(object) + offset, &out,
                                 sizeof(out));
}

// TryWrite copies value to the field offset bytes into object, and reports
// whether that memory is writable.
template <typename T>
bool TryWrite(void* object, size_t offset, const T& value) {
  static_assert(std::is_trivially_copyable_v<T>);
  return gameinterop::WriteNative(static_cast<unsigned char*>(object) + offset, &value,
                                  sizeof(value));
}

// Cached returns the value cache keeps under key, filling it from resolve on
// the first ask. A failure is not kept, so the next ask tries again.
template <typename Cache, typename Key, typename Resolve>
Result<typename Cache::mapped_type> Cached(Cache& cache, Key key, Resolve resolve) {
  if (auto found = cache.find(key); found != cache.end()) {
    return found->second;
  }
  MODLOCK_TRY(value, resolve());
  return cache.emplace(std::move(key), std::move(*value)).first->second;
}

// kMaxChanges bounds the button changes, and separately the launches, one
// mod has not yet received.
inline constexpr size_t kMaxChanges = 256;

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
inline Result<ListHeader> ReadList(const unsigned char* address) {
  ListHeader list;
  if (!gameinterop::ReadNative(address, &list, sizeof(list))) {
    return std::unexpected("cannot read the list");
  }
  if (list.size < 0 || list.size > list.capacity || list.capacity > kMaxList) {
    return std::unexpected("the list is not initialized");
  }
  return list;
}

// LiveEntity resolves a handle to its live entity.
inline Result<void*> LiveEntity(uint32_t handle) {
  auto entities = gameinterop::ResolveLiveEntitySystem();
  if (!entities) {
    return std::unexpected(entities.error());
  }
  auto* entity = gameinterop::EntityInstance(*entities, handle);
  if (entity == nullptr) {
    return std::unexpected("no live entity has that handle");
  }
  return entity;
}

// FindHero resolves a request's hero by its identifier or its name.
template <typename Request>
Result<gameinterop::HeroDefinition> FindHero(const gameinterop::HeroDefinitions& heroes,
                                             const Request& request) {
  if (request.hero_case() == Request::kHeroId) {
    return heroes.Find(request.hero_id());
  }
  return heroes.Find(request.hero_name());
}

}  // namespace modlock::wasm
