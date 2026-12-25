#include "modlock/gameinterop/modifier_slots.h"

#include <algorithm>
#include <utility>

#if defined(_WIN32)
#include <safetyhook.hpp>

#include "modlock/gameinterop/engine_server.h"
#endif

namespace modlock::gameinterop {
namespace {

#if defined(_WIN32)
// The signature of modifier.assign-slot holds these three offsets, so it no
// longer matches once the game moves one of them.
constexpr size_t kModifierSlot = 0x9c;  // m_iStringIndex, negative without a slot
constexpr size_t kFreeCount = 0x560;    // CModifierGameSystem's free slots
constexpr size_t kFreeSlots = 0x568;

// A wrong value in these two would only miss the slot a kind left.
constexpr size_t kModifierSubclass = 0x18;
constexpr size_t kModifierProperty = 0x20;

safetyhook::InlineHook* g_assign = nullptr;
safetyhook::InlineHook* g_free = nullptr;
ModifierSlots* g_slots = nullptr;
const EngineServer* g_server = nullptr;

template <typename T>
T& At(void* object, size_t offset) {
  return *reinterpret_cast<T*>(static_cast<uint8_t*>(object) + offset);
}

// AssignSlot runs in place of the game's own, which gives a modifier the last
// of the free slots, or adds one when none is free.
void AssignSlot(void* system, void* modifier) {
  // A modifier keeps the slot it has.
  if (At<int32_t>(modifier, kModifierSlot) >= 0) {
    g_assign->call<void>(system, modifier);
    return;
  }

  // Put the chosen slot last, or hide the free ones to have one added.
  const ModifierKind kind{At<void*>(modifier, kModifierProperty),
                          At<uint32_t>(modifier, kModifierSubclass)};
  int32_t& count = At<int32_t>(system, kFreeCount);
  const int32_t held = count;
  if (held > 0) {
    if (const auto clock = g_server->ReadClock()) {
      const std::span<int32_t> free{At<int32_t*>(system, kFreeSlots), static_cast<size_t>(held)};
      if (const auto chosen = g_slots->Choose(kind, free, clock->current_time)) {
        std::rotate(free.begin() + *chosen, free.begin() + *chosen + 1, free.end());
      } else {
        count = 0;
      }
    }
  }
  const bool hidden = count != held;
  const bool added = count <= 0;
  g_assign->call<void>(system, modifier);
  if (hidden) {
    count = held;
  }

  // Remember who holds the slot.
  if (const int32_t slot = At<int32_t>(modifier, kModifierSlot); slot >= 0) {
    g_slots->Assign(slot, kind, added);
  }
}

// FreeSlot runs around the game's own, which marks a modifier's entry removed
// and appends its slot to the free ones. It leaves a modifier that keeps its
// slot alone.
void FreeSlot(void* system, void* modifier) {
  const int32_t slot = At<int32_t>(modifier, kModifierSlot);
  g_free->call<void>(system, modifier);
  if (slot < 0 || At<int32_t>(modifier, kModifierSlot) >= 0) {
    return;
  }
  if (const auto clock = g_server->ReadClock()) {
    g_slots->Free(slot, clock->current_time);
  }
}

// CreateHook creates the disabled hook that has replacement run for the
// function id names.
std::expected<safetyhook::InlineHook, std::string> CreateHook(const ModuleImage& server,
                                                              const char* id,
                                                              void (*replacement)(void*, void*)) {
  auto target = ResolveSignature(server, id);
  if (!target) {
    return std::unexpected(target.error());
  }
  auto hook = safetyhook::create_inline(reinterpret_cast<void*>(*target),
                                        reinterpret_cast<void*>(replacement),
                                        safetyhook::InlineHook::StartDisabled);
  if (!hook) {
    return std::unexpected(std::string("could not create the hook for ") + id);
  }
  return hook;
}
#endif

}  // namespace

std::optional<size_t> ModifierSlots::Choose(const ModifierKind& kind, std::span<const int32_t> free,
                                            float now) {
  // Look from the slot freed last for the one this kind left, or the first that
  // is no longer kept.
  const size_t last = free.size() - 1;
  const size_t scanned = std::min(free.size(), kScanned);
  for (size_t step = 0; step < scanned; ++step) {
    const auto slot = static_cast<size_t>(free[last - step]);
    if (slot >= table_.size() || now < table_[slot].freed || now >= table_[slot].freed + kKept ||
        table_[slot].kind == kind) {
      return last - step;
    }
  }

  // Every one is kept for another kind. Add a slot within the limits.
  if (scanned == free.size() && grown_ < kGrowth && table_.size() < kFull) {
    ++grown_;
    return std::nullopt;
  }
  return last;
}

void ModifierSlots::Assign(int32_t slot, const ModifierKind& kind, bool added) {
  const auto at = static_cast<size_t>(slot);
  if (added && at < table_.size()) {
    table_.clear();
    grown_ = 0;
  }
  if (at >= table_.size()) {
    table_.resize(at + 1);
  }
  table_[at].kind = kind;
}

void ModifierSlots::Free(int32_t slot, float now) {
  if (const auto at = static_cast<size_t>(slot); at < table_.size()) {
    table_[at].freed = now;
  }
}

struct ModifierSlotHook::Impl {
#if defined(_WIN32)
  safetyhook::InlineHook assign;
  safetyhook::InlineHook free;
  ModifierSlots slots;
  EngineServer server;

  ~Impl() {
    if (g_slots != &slots) {
      return;
    }
    assign.reset();
    free.reset();
    g_assign = nullptr;
    g_free = nullptr;
    g_slots = nullptr;
    g_server = nullptr;
  }
#endif
};

ModifierSlotHook::ModifierSlotHook(std::unique_ptr<Impl> impl) : impl_(std::move(impl)) {}

ModifierSlotHook::ModifierSlotHook(ModifierSlotHook&&) noexcept = default;
ModifierSlotHook& ModifierSlotHook::operator=(ModifierSlotHook&&) noexcept = default;
ModifierSlotHook::~ModifierSlotHook() = default;

std::expected<ModifierSlotHook, std::string> ModifierSlotHook::Install(const ModuleImage& server) {
#if defined(_WIN32)
  // Install once.
  if (g_slots) {
    return std::unexpected("modifier slot hook is already installed");
  }
  auto engine = EngineServer::Resolve();
  if (!engine) {
    return std::unexpected(engine.error());
  }

  // Create both hooks disabled, since one is of no use without the other.
  auto assign = CreateHook(server, "modifier.assign-slot", &AssignSlot);
  if (!assign) {
    return std::unexpected(assign.error());
  }
  auto free = CreateHook(server, "modifier.free-slot", &FreeSlot);
  if (!free) {
    return std::unexpected(free.error());
  }

  // Publish the state and enable them.
  auto impl = std::make_unique<Impl>();
  impl->assign = std::move(*assign);
  impl->free = std::move(*free);
  impl->server = *engine;
  g_assign = &impl->assign;
  g_free = &impl->free;
  g_slots = &impl->slots;
  g_server = &impl->server;
  if (!impl->free.enable() || !impl->assign.enable()) {
    return std::unexpected("modifier slot hook activation failed");
  }
  return ModifierSlotHook(std::move(impl));

#else
  // Other platforms have no native server.
  (void)server;
  return std::unexpected("the modifier slot hook requires the Windows host");
#endif
}

}  // namespace modlock::gameinterop
