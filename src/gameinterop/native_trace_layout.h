#pragma once

#include <cstddef>
#include <cstdint>
#include <optional>

#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/native_trace.h"

namespace modlock::gameinterop {

// GameTrace is the installed VPhys2 contact layout shared by queries and
// projectile impact callbacks. Its entity pointers are borrowed on the engine thread.
struct alignas(16) GameTrace {
  void* surface = nullptr;
  void* entity = nullptr;
  void* hitbox = nullptr;
  void* body = nullptr;
  void* shape = nullptr;
  std::uint64_t contents = 0;
  std::byte transform[32]{};
  std::byte attributes[40]{};
  TraceVector start{};
  TraceVector end{};
  TraceVector normal{};
  TraceVector point{};
  float offset = 0;
  float fraction = 1;
  std::int32_t triangle = -1;
  // Copied with the triangle from the hit since game build 6711; -1 when unset.
  std::int32_t triangle_detail = -1;
  std::int16_t bone = -1;
  std::uint8_t ray_type = 0;
  bool start_solid = false;
  bool exact = false;
  std::byte padding[3]{};
};

static_assert(sizeof(GameTrace) == 192);
static_assert(offsetof(GameTrace, fraction) == 0xac);
static_assert(offsetof(GameTrace, start_solid) == 0xbb);

inline TraceResult ReadGameTrace(const GameTrace& native) {
  // Copy the trace's geometry.
  TraceResult result;
  result.position = native.end;
  result.normal = native.normal;
  result.start = native.start;
  result.end = native.end;
  result.exact_position = native.point;
  result.fraction = native.fraction;

  // Copy what it hit.
  result.hit_offset = native.offset;
  result.contents = native.contents;
  result.entity_handle = ReferenceHandleOf(native.entity);
  result.triangle = native.triangle;
  result.hitbox_bone = native.bone;
  result.start_in_solid = native.start_solid;
  result.exact_hit_point = native.exact;
  return result;
}

// ProjectileContact is what the server's projectile contact handler
// (projectile.contact) receives since game build 6905:
//
//   void Contact(CCitadelProjectile* projectile, CBaseEntity* hit,
//                const Vector* end, const Vector* normal,
//                const RnCollisionAttr_t* attributes, const Vector* velocity,
//                bool trigger);
//
// Every 6909 caller points end, normal and attributes into one GameTrace
// (+0x84, +0x90 and +0x50) and passes the projectile's m_vLastAbsVelocity as
// velocity. Builds through 6899 passed the whole GameTrace as the third
// argument instead, so reading end as a GameTrace reads past the vector into
// the caller's frame. The pointers are borrowed for the handler's call.
struct ProjectileContact {
  TraceVector end{};
  TraceVector normal{};
  std::optional<std::uint32_t> entity_handle;
};

// ReadProjectileContact maps a contact to the TraceResult a projectile impact
// reports. The handler receives no sweep origin, so start is the strike point
// and the segment is degenerate; fraction 0 marks the contact as a hit.
inline TraceResult ReadProjectileContact(const ProjectileContact& contact) {
  TraceResult result;
  result.position = contact.end;
  result.normal = contact.normal;
  result.start = contact.end;
  result.end = contact.end;
  result.exact_position = contact.end;
  result.fraction = 0;
  result.entity_handle = contact.entity_handle;
  return result;
}

}  // namespace modlock::gameinterop
