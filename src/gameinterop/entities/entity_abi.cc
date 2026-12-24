#include "modlock/gameinterop/entity_abi.h"

#include <array>
#include <atomic>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <optional>
#include <string_view>

#include "gameinterop/live_memory.h"
#include "modlock/gameinterop/mapped_module_image.h"
#include "modlock/gameinterop/virtual_slots.h"

namespace modlock::gameinterop {
namespace {

// An entity reaches its schema class through CEntityIdentity::m_pClass,
// CEntityClass::m_pClassInfo and CEntityClassInfo::m_pSchemaBinding
// (sourcesdk public/entity2/entityidentity.h and entityclass.h).
constexpr size_t kIdentityClass = 0x08;
constexpr size_t kEntityClassInfo = 0x58;
constexpr size_t kClassInfoSchemaBinding = 0x28;

// kMaxDesignerName and kMaxEntityName bound the scans for a name's terminator.
constexpr size_t kMaxDesignerName = 128;
constexpr size_t kMaxEntityName = 256;

// IdentityString borrows the pooled string at offset in entity's identity,
// or returns empty when the pointer is null, a character fails accept, or no
// terminator falls within limit characters.
template <typename Accept>
std::string_view IdentityString(void* entity, size_t offset, size_t limit, Accept accept) {
  const auto* identity = static_cast<const uint8_t*>(IdentityOf(entity));
  if (identity == nullptr) {
    return {};
  }
  const auto text = ReadAt<const char*>(identity, offset);
  if (text == nullptr) {
    return {};
  }
  for (size_t i = 0; i < limit; ++i) {
    if (!text[i]) {
      return {text, i};
    }
    if (!accept(text[i])) {
      return {};
    }
  }
  return {};
}

// Teleport calls CBaseEntity::Teleport. Null pose pointers preserve placement.
// An unresolved slot leaves the entity in place.
void Teleport(void* entity, const float* position, const float* angles, const float* velocity) {
  // Find the entity's Teleport slot, resolved once: the resolver's answer,
  // a failure included, holds for the game build.
  if (entity == nullptr) {
    return;
  }
  static const auto slot = ResolveVirtualSlot("entity.teleport");
  if (!slot) {
    return;
  }

  // Call it through the entity's vtable.
  using TeleportFn = void (*)(void*, const float*, const float*, const float*);
  auto** table = *static_cast<void***>(entity);
  reinterpret_cast<TeleportFn>(table[*slot])(entity, position, angles, velocity);
}

// NetworkStateNotificationOf resolves the shared replication entry for preflight
// and publication, so callers never maintain a second copy of its ABI slot.
void* NetworkStateNotificationOf(void* entity) {
  // Find the entity's notification slot, resolved once since replication
  // asks on every state change.
  if (!entity) {
    return nullptr;
  }
  static const auto slot = ResolveVirtualSlot("entity.network-state-changed");
  if (!slot) {
    return nullptr;
  }

  // Read it from the entity's vtable.
  auto* table = *static_cast<void***>(entity);
  return table ? table[*slot] : nullptr;
}

// ReadLink copies the pointer at base + offset through read, or returns null
// when read fails or base is null.
const void* ReadLink(const void* base, size_t offset, const BoundedReader& read) {
  const void* value = nullptr;
  if (base == nullptr || !read(static_cast<const uint8_t*>(base) + offset, &value, sizeof(value))) {
    return nullptr;
  }
  return value;
}

}  // namespace

bool InteropTraceEnabled() {
  const char* value = std::getenv("MODLOCK_INTEROP_TRACE");
  return value != nullptr && value[0] == '1';
}

void TeleportEntity(void* entity, const std::array<float, 3>& position,
                    const std::array<float, 3>& angles, const std::array<float, 3>& velocity) {
  Teleport(entity, position.data(), angles.data(), velocity.data());
}

void TeleportEntity(void* entity, float x, float y, float z) {
  TeleportEntity(entity, {x, y, z}, {}, {});
}

void TeleportEntity(void* entity, const float* position, const float* angles,
                    const float* velocity) {
  Teleport(entity, position, angles, velocity);
}

void SetEntityVelocity(void* entity, const std::array<float, 3>& velocity) {
  Teleport(entity, nullptr, nullptr, velocity.data());
}

void* IdentityOf(void* entity) {
  return entity == nullptr ? nullptr : ReadAt<void*>(entity, kIdentityOffset);
}

std::string_view DesignerName(void* entity) {
  // Accept only a short lowercase identifier.
  return IdentityString(entity, kIdentityDesignerNameOffset, kMaxDesignerName, [](char c) {
    return (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_';
  });
}

std::string_view EntityName(void* entity) {
  // Accept any printable text, as Hammer and the targetname key value allow.
  return IdentityString(entity, kIdentityNameOffset, kMaxEntityName,
                        [](char c) { return c >= ' ' && c <= '~'; });
}

std::optional<uint32_t> ReferenceHandleOf(void* entity) {
  // Read the identity, which must point back at the entity.
  auto* identity = static_cast<const uint8_t*>(IdentityOf(entity));
  if (identity == nullptr || ReadAt<void*>(identity, kIdentityInstanceOffset) != entity) {
    return std::nullopt;
  }

  // A deleted or deleting entity has no handle.
  const auto stored = ReadAt<uint32_t>(identity, kIdentityEHandleOffset);
  const auto flags = ReadAt<uint32_t>(identity, kIdentityFlagsOffset);
  return LiveHandleOf(stored, flags);
}

std::expected<const void*, std::string> SchemaClassOfEntity(void* entity,
                                                            const BoundedReader& read) {
  const void* identity = ReadLink(entity, kIdentityOffset, read);
  if (identity == nullptr || ReadLink(identity, 0, read) != entity) {
    return std::unexpected("the entity has no live identity");
  }
  return SchemaClassOfEntityClass(ReadLink(identity, kIdentityClass, read), read);
}

std::expected<const void*, std::string> SchemaClassOfEntityClass(const void* entity_class,
                                                                 const BoundedReader& read) {
  const void* binding =
      ReadLink(ReadLink(entity_class, kEntityClassInfo, read), kClassInfoSchemaBinding, read);
  if (binding == nullptr || ReadLink(binding, 0, read) != binding) {
    return std::unexpected("the entity's schema class is unreadable");
  }
  return binding;
}

std::expected<void*, std::string> EntitySystemFromResourceService(void* resource_service) {
  if (resource_service == nullptr) {
    return std::unexpected("the resource service instance is not resolved yet");
  }
  return ReadAt<void*>(resource_service, kResourceServiceEntitySystemOffset);
}

namespace {

// EntityChunk returns the identities in one chunk of the entity list, or null
// when the game has not allocated it.
const uint8_t* EntityChunk(const void* entity_system, uint32_t chunk) {
  return ReadAt<const uint8_t*>(entity_system, kEntityListOffset + chunk * sizeof(void*));
}

}  // namespace

std::vector<void*> EntityInstances(void* entity_system) {
  // An unresolved system has no entities.
  std::vector<void*> instances;
  if (!entity_system) {
    return instances;
  }

  // Each chunk of the entity list holds the identities of consecutive indexes.
  for (uint32_t chunk = 0; chunk < kMaxEntityLists; ++chunk) {
    const auto* entries = EntityChunk(entity_system, chunk);
    if (!entries) {
      continue;
    }
    for (uint32_t index = 0; index < kMaxEntitiesInList; ++index) {
      // Each live entry whose handle matches its index is an instance.
      const auto* identity = entries + index * kIdentitySize;
      void* instance = ReadAt<void*>(identity, kIdentityInstanceOffset);
      if (!instance || IdentityOf(instance) != identity) {
        continue;
      }
      auto handle = ReferenceHandleOf(instance);
      if (handle && EntityIndexOf(*handle) == chunk * kMaxEntitiesInList + index) {
        instances.push_back(instance);
      }
    }
  }
  return instances;
}

void* EntityInstance(void* entity_system, uint32_t handle) {
  // A missing system or invalid handle names no entity.
  if (!entity_system || handle == kInvalidEHandleIndex) {
    return nullptr;
  }

  // Find the handle's chunk.
  const uint32_t index = EntityIndexOf(handle);
  const auto* chunk = EntityChunk(entity_system, index / kMaxEntitiesInList);
  if (!chunk) {
    return nullptr;
  }

  // The identity must point at a live entity holding this handle.
  const auto* identity = chunk + (index % kMaxEntitiesInList) * kIdentitySize;
  void* instance = ReadAt<void*>(identity, kIdentityInstanceOffset);
  if (!instance || IdentityOf(instance) != identity || ReferenceHandleOf(instance) != handle) {
    return nullptr;
  }
  return instance;
}

namespace {

// TraceResourceService prints the resource service's first slots when
// diagnosing a shifted native layout.
void TraceResourceService(void* resource_service) {
  // Trace only when interop tracing is on.
  static const bool trace = InteropTraceEnabled();
  if (!trace) {
    return;
  }

  // Print the service pointer and each slot.
  const auto* service = static_cast<const unsigned char*>(resource_service);
  std::fprintf(stderr, "[modlock] interop trace: resource_service=%p\n", resource_service);
  for (size_t offset = 0; offset < 0x100; offset += sizeof(void*)) {
    const auto value = ReadAt<void*>(service, offset);
    std::fprintf(stderr, "[modlock] interop trace: service+0x%02zx = %p\n", offset, value);
  }
  std::fflush(stderr);
}

}  // namespace

std::expected<void*, std::string> ResolveLiveEntitySystem() {
  // Borrow the game resource service once. The engine keeps one for the
  // process, and finding it walks the loaded modules and the interface list,
  // which every pawn read would otherwise pay. A failure resolves again on
  // the next call, since the engine may not have loaded yet.
  static std::atomic<void*> cached{nullptr};
  void* resource_service = cached.load(std::memory_order_acquire);
  if (resource_service == nullptr) {
    // Find it through the engine's factory and keep it.
    const auto resolved = ResolveEngineInterface(L"engine2.dll", kGameResourceServiceServerVersion);
    if (!resolved) {
      return std::unexpected(resolved.error());
    }
    resource_service = *resolved;
    cached.store(resource_service, std::memory_order_release);
    TraceResourceService(resource_service);
  }

  // The entity system changes with the map, so read it on every call.
  return EntitySystemFromResourceService(resource_service);
}

bool CanNotifyEntityStateChanged(void* entity) {
  return NetworkStateNotificationOf(entity) != nullptr;
}

bool NotifyEntityStateChanged(void* entity) {
  // Find the entity's notification call.
  auto* notification = NetworkStateNotificationOf(entity);
  if (!notification) {
    return false;
  }

  // Windows x64 NetworkStateChanged_t full-change form.
  struct alignas(8) FullChange {
    uint32_t flag = 0;
    uint32_t padding = 0;
    std::byte offsets_and_names[40]{};
    int32_t unknown = -1;
    int32_t array_index = -1;
    int32_t path_index = -1;
    int16_t mode = 0;
    int16_t tail = 0;
  } changed;

  // Send a full change.
  static_assert(sizeof(FullChange) == 64);
  using Notify = void (*)(void*, const FullChange&);
  reinterpret_cast<Notify>(notification)(entity, changed);
  return true;
}

}  // namespace modlock::gameinterop
