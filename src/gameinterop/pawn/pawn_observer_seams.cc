#include <algorithm>
#include <optional>

#include "gameinterop/live_memory.h"
#include "gameinterop/pawn/pawn_observer_internal.h"
#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/mapped_module_image.h"
#include "modlock/gameinterop/pawn_observer.h"
#include "modlock/gameinterop/virtual_slots.h"

#if defined(_WIN32)
#include <windows.h>
#endif

namespace modlock::gameinterop {

namespace {

// EffectiveMaxHealth reads the maximum health the pawn's override calculates
// from progression and modifiers. m_iMaxHealth can stay zero while it is
// positive.
std::optional<int32_t> EffectiveMaxHealth(void* pawn) {
  // Every observation reads it, so its slot is resolved once.
  if (!pawn) {
    return std::nullopt;
  }
  static const auto slot = ResolveVirtualSlot("entity.max-health");
  if (!slot) {
    return std::nullopt;
  }
  auto** table = *static_cast<void***>(pawn);
  if (!table || !table[*slot]) {
    return std::nullopt;
  }
  const int32_t value = reinterpret_cast<int32_t (*)(void*)>(table[*slot])(pawn);
  return value > 0 ? std::optional(value) : std::nullopt;
}

#if defined(_WIN32)
// CheckChargeQueries checks that table holds both charge queries inside the
// server module mapped at server, and that each points to code there.
std::expected<void, std::string> CheckChargeQueries(void** table, const AbilityChargeSlots& slots,
                                                    const void* server) {
  const auto mapped = [server](const void* address, MEMORY_BASIC_INFORMATION& memory) {
    return VirtualQuery(address, &memory, sizeof(memory)) && memory.AllocationBase == server &&
           memory.State == MEM_COMMIT;
  };
  MEMORY_BASIC_INFORMATION memory{};
  const size_t entries = std::max(slots.has_charges, slots.max_charges) + 1;
  if (!table || !mapped(table, memory) ||
      reinterpret_cast<uintptr_t>(table + entries) >
          reinterpret_cast<uintptr_t>(memory.BaseAddress) + memory.RegionSize) {
    return std::unexpected("ability charge vtable is outside the mapped server");
  }
  constexpr DWORD kExecutable =
      PAGE_EXECUTE | PAGE_EXECUTE_READ | PAGE_EXECUTE_READWRITE | PAGE_EXECUTE_WRITECOPY;
  for (const auto slot : {slots.has_charges, slots.max_charges}) {
    if (!mapped(table[slot], memory) || !(memory.Protect & kExecutable)) {
      return std::unexpected("ability charge target is not mapped server code");
    }
  }
  return {};
}
#endif

// ChargeReader reads the most charges an ability holds, or zero for one that
// has none. It resolves the queries once, since the loaded server module
// outlives the observer that keeps it.
class ChargeReader {
 public:
  std::expected<int32_t, std::string> operator()(void* ability) {
#if defined(_WIN32)
    // Resolve the charge query slots once.
    const void* server = GetModuleHandleW(L"server.dll");
    if (!server || !ability) {
      return std::unexpected("native charge capability unavailable");
    }
    if (!slots_) {
      const auto image = MappedModuleImage::ForModule(L"server.dll");
      if (!image) {
        return std::unexpected(image.error());
      }
      slots_ = ResolveAbilityChargeSlots(*image);
    }
    if (!*slots_) {
      return std::unexpected(slots_->error());
    }

    // Ask the ability, once both queries are known to run server code.
    const auto& slots = **slots_;
    auto** table = *static_cast<void***>(ability);
    if (auto checked = CheckChargeQueries(table, slots, server); !checked) {
      return std::unexpected(checked.error());
    }
    if (!reinterpret_cast<bool (*)(void*)>(table[slots.has_charges])(ability)) {
      return 0;
    }
    const auto maximum = reinterpret_cast<int32_t (*)(void*)>(table[slots.max_charges])(ability);
    if (maximum <= 0) {
      return std::unexpected("native ability charge maximum is invalid");
    }
    return maximum;
#else
    static_cast<void>(ability);
    return std::unexpected("native ability charge capability requires Windows");
#endif
  }

 private:
  std::optional<std::expected<AbilityChargeSlots, std::string>> slots_;
};

// IsHeroPawn reports whether pawn is a CCitadelPlayerPawn. Its first base is
// the shared pawn base that the spectator's CCitadelObserverPawn extends with
// no fields.
bool IsHeroPawn(void* pawn) {
  const auto schema = SchemaClassOfEntity(pawn, ReadLive);
  return schema && SchemaClassDerivesFrom(*schema, "CCitadelPlayerPawn");
}

// IsPlayerController reports whether entity is a CCitadelPlayerController.
bool IsPlayerController(void* entity) {
  const auto schema = SchemaClassOfEntity(entity, ReadLive);
  return schema && SchemaClassDerivesFrom(*schema, "CCitadelPlayerController");
}

}  // namespace

PawnObserver::Seams PawnObserver::LiveSeams(bool movement_enabled) {
  return Seams{
      .entity_system = [] { return ResolveLiveEntitySystem(); },
      // Occupancy and xuid come from the engine-reported client lifecycle only.
      .slot_state = [](int32_t slot) { return ConnectionTracker::StateForSlot(slot); },
      .layout = [movement_enabled] { return ResolveEntityLayout(movement_enabled); },
      .ability_layout = [] { return ResolveAbilityLayout(); },
      .effective_max_health = EffectiveMaxHealth,
      .max_charges = ChargeReader(),
      .prepare =
          [] {
            static_cast<void>(ResolveVirtualSlot("entity.max-health"));
            PrepareUpgradeBonuses();
          },
      .hero_pawn = IsHeroPawn,
      .player_controller = IsPlayerController,
  };
}

}  // namespace modlock::gameinterop
