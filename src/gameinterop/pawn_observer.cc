#include "modlock/gameinterop/pawn_observer.h"

#include <algorithm>
#include <cmath>
#include <cstdio>
#include <cstring>
#include <span>
#include <utility>

#include "live_memory.h"
#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/player_teams.h"
#include "pawn_observer_internal.h"

namespace modlock::gameinterop {

unsigned char* EntityListOf(void* entity_system) {
  return static_cast<unsigned char*>(entity_system) + kEntityListOffset;
}

unsigned char* IdentityOfIndex(unsigned char* entity_list, uint32_t index) {
  // Find the identity's slot in its chunk.
  if (index >= kMaxEntitiesInList * kMaxEntityLists) {
    return nullptr;
  }
  auto* chunks = reinterpret_cast<unsigned char**>(entity_list);
  unsigned char* chunk = chunks[index / kMaxEntitiesInList];
  if (chunk == nullptr) {
    return nullptr;
  }
  unsigned char* identity = chunk + (index % kMaxEntitiesInList) * kIdentitySize;

  // The identity must hold this index and a live instance.
  const auto ehandle = ReadAt<uint32_t>(identity, kIdentityEHandleOffset);
  if (EntityIndexOf(ehandle) != index) {
    return nullptr;
  }
  const auto instance = ReadAt<void*>(identity, kIdentityInstanceOffset);
  if (instance == nullptr) {
    return nullptr;
  }

  // CEntityInstance::m_pEntity must point back at the identity that produced
  // the instance (sourcesdk public/entity2/entityinstance.h).
  const auto back = ReadAt<void*>(instance, kIdentityOffset);
  if (back != identity) {
    return nullptr;
  }
  return identity;
}

unsigned char* IdentityOfHandle(unsigned char* entity_list, uint32_t handle) {
  // Find the identity at the handle's index.
  if (handle == kInvalidEHandleIndex) {
    return nullptr;
  }
  const uint32_t index = EntityIndexOf(handle);
  auto* identity = IdentityOfIndex(entity_list, index);
  if (identity == nullptr) {
    return nullptr;
  }

  // The identity must be live and carry the handle's serial.
  const auto ehandle = ReadAt<uint32_t>(identity, kIdentityEHandleOffset);
  const auto flags = ReadAt<uint32_t>(identity, kIdentityFlagsOffset);
  if (LiveHandleOf(ehandle, flags) != handle) {
    return nullptr;
  }
  return identity;
}

void* InstanceOf(unsigned char* identity) {
  return ReadAt<void*>(identity, kIdentityInstanceOffset);
}

void* EntityOfIndex(unsigned char* entity_list, uint32_t index) {
  auto* identity = IdentityOfIndex(entity_list, index);
  return identity ? InstanceOf(identity) : nullptr;
}

void* EntityOfHandle(unsigned char* entity_list, uint32_t handle) {
  auto* identity = IdentityOfHandle(entity_list, handle);
  return identity ? InstanceOf(identity) : nullptr;
}

const float* AbsOriginOf(const EntityLayout& layout, void* pawn) {
  // Follow the body component to its scene node's origin.
  const auto body = ReadAt<void*>(pawn, layout.body_component);
  if (body == nullptr) {
    return nullptr;
  }
  void* scene_node = nullptr;
  std::memcpy(&scene_node, static_cast<const unsigned char*>(body) + layout.scene_node,
              sizeof(scene_node));
  if (scene_node == nullptr) {
    return nullptr;
  }
  return reinterpret_cast<const float*>(static_cast<const unsigned char*>(scene_node) +
                                        layout.abs_origin);
}

bool AllFinite(std::span<const float> values) {
  return std::ranges::all_of(values, [](float value) { return std::isfinite(value); });
}

PawnObserver::PawnObserver() : PawnObserver(LiveSeams(), false) {}

PawnObserver::PawnObserver(Seams seams, bool movement_enabled)
    : seams_(std::move(seams)), movement_enabled_(movement_enabled) {}

void PawnObserver::NoteDegradation(const char* reason) {
  if (!degradation_logged_) {
    degradation_logged_ = true;
    std::fprintf(stderr, "[modlock] pawn observation degraded: %s\n", reason);
    std::fflush(stderr);
  }
}

std::expected<void, std::string> PawnObserver::ResolveLayout() {
  // Resolve the layout once and keep it.
  if (offsets_ok_) {
    return {};
  }
  if (!seams_.layout) {
    return std::unexpected("player layout unavailable");
  }
  auto layout = seams_.layout();
  if (!layout) {
    return std::unexpected(layout.error());
  }
  layout_ = *layout;
  offsets_ok_ = true;
  return {};
}

std::expected<void, std::string> PawnObserver::ResolveHeroLayout() {
  if (auto resolved = ResolveLayout(); !resolved) {
    return resolved;
  }
  if (!layout_.hero_pawn_handle) {
    return std::unexpected("native hero pawn handle unavailable");
  }
  return {};
}

void PawnObserver::Prepare() {
  static_cast<void>(ResolveLayout());
  if (seams_.prepare) {
    seams_.prepare();
  }
}

uint32_t PawnObserver::ObservedPawnHandle(const void* controller) const {
  // Death or a watch can switch the active pawn to a spectator or a camera
  // while the hero remains available for observation and round restoration.
  const auto* bytes = static_cast<const unsigned char*>(controller);
  const size_t field = bytes[layout_.team] == kSpectatorTeam
                           ? layout_.pawn_handle
                           : layout_.hero_pawn_handle.value_or(layout_.pawn_handle);
  return ReadAt<uint32_t>(bytes, field);
}

std::expected<void*, const char*> PawnObserver::HeroPawnOf(unsigned char* entity_list,
                                                           uint32_t handle) const {
  // Resolve the live pawn through the serial proof.
  auto* identity = IdentityOfHandle(entity_list, handle);
  if (identity == nullptr) {
    return std::unexpected("player pawn failed the serial proof");
  }
  void* pawn = InstanceOf(identity);
  if (pawn == nullptr) {
    return std::unexpected("player pawn identity carries no instance");
  }

  // Only a hero pawn carries the fields its readers expect.
  if (!seams_.hero_pawn || !seams_.hero_pawn(pawn)) {
    return std::unexpected("player pawn is not a hero pawn");
  }
  return pawn;
}

void PawnObserver::Invalidate() {
  // Forget every resolved layout.
  offsets_ok_ = false;
  layout_ = {};
  ability_layout_.reset();
  trace_slot_occupied_ = false;

  // The old world cannot publish a pawn it was still creating.
  pending_selections_.clear();
}

std::expected<PawnObserver::Located, std::string> PawnObserver::Locate(int32_t slot) const {
  // The slot needs a connected client and a resolved layout.
  const auto connection =
      seams_.slot_state ? seams_.slot_state(slot) : ConnectionTracker::SlotState{};
  if (!connection.occupied) {
    return std::unexpected("player slot is empty");
  }
  if (!offsets_ok_ || !seams_.entity_system) {
    return std::unexpected("pawn layout is unresolved");
  }

  // Find the controller at index slot + 1.
  auto system = seams_.entity_system();
  if (!system) {
    return std::unexpected(system.error());
  }
  auto* list = EntityListOf(*system);
  auto* controller = EntityOfIndex(list, slot + 1);
  if (!controller) {
    return std::unexpected("player controller unavailable");
  }

  // Resolve the hero pawn it selects.
  const uint32_t handle = ObservedPawnHandle(controller);
  const auto pawn = HeroPawnOf(list, handle);
  if (!pawn) {
    return std::unexpected(pawn.error());
  }
  return Located{*pawn, list, handle, connection.generation};
}

std::expected<PawnObserver::Located, std::string> PawnObserver::Relocate(
    int32_t slot, const Located& before) const {
  auto here = Locate(slot);
  if (!here || here->pawn_handle != before.pawn_handle || here->generation != before.generation) {
    return std::unexpected("player pawn changed during the call");
  }
  return here;
}

void* PawnObserver::PawnForSlot(int32_t slot) const {
  const auto here = Locate(slot);
  return here ? here->pawn : nullptr;
}

std::optional<uint32_t> PawnObserver::PawnHandleForSlot(int32_t slot) const {
  const auto here = Locate(slot);
  return here ? std::optional(here->pawn_handle) : std::nullopt;
}

std::optional<int32_t> PawnObserver::SlotOfPawn(uint32_t handle) const {
  // An invalid handle names no pawn, though an empty controller holds one.
  if (handle == kInvalidEHandleIndex || !offsets_ok_ || !seams_.entity_system ||
      !seams_.slot_state) {
    return std::nullopt;
  }
  auto system = seams_.entity_system();
  if (!system) {
    return std::nullopt;
  }

  // Compare each connected player's selected pawn with the handle.
  auto* list = EntityListOf(*system);
  for (int32_t slot = 0; slot < kMaxPlayerSlots; ++slot) {
    if (!seams_.slot_state(slot).occupied) {
      continue;
    }
    auto* controller = EntityOfIndex(list, slot + 1);
    if (controller && ObservedPawnHandle(controller) == handle) {
      return slot;
    }
  }
  return std::nullopt;
}

}  // namespace modlock::gameinterop
