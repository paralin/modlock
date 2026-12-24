#include <memory>

#include "modlock/gameinterop/mapped_module_image.h"
#include "modlock/gameinterop/pawn_functions.h"

#if defined(_WIN32)
#include <safetyhook.hpp>
#endif

namespace modlock::gameinterop {

namespace {

using NativeCreateAbility = void* (*)(void*, void*, uint16_t, uint64_t, bool, void*);

#if defined(_WIN32)
// SlotRequest is scoped to one mod creation on the engine thread. Native
// auxiliary creations and allocations on other threads keep their own rules.
struct SlotRequest {
  void* component;
  void* definition;
  uint16_t slot;
};

thread_local const SlotRequest* g_slot_request = nullptr;

class ScopedSlotRequest {
 public:
  explicit ScopedSlotRequest(const SlotRequest& request) : previous_(g_slot_request) {
    g_slot_request = &request;
  }

  ~ScopedSlotRequest() { g_slot_request = previous_; }

 private:
  const SlotRequest* previous_;
};

// SlotSelection lives while any resolved creator holds it. Callers release
// creators at world shutdown, before the borrowed server module unloads.
struct SlotSelection;
SlotSelection* g_slot_selection = nullptr;
std::weak_ptr<SlotSelection> g_shared_slot_selection;

struct SlotSelection {
  void* target = nullptr;
  safetyhook::InlineHook hook;

  ~SlotSelection() {
    hook.reset();
    if (g_slot_selection == this) {
      g_slot_selection = nullptr;
    }
  }

  void* Create(NativeCreateAbility create, void* component, void* definition, uint16_t slot,
               uint64_t upgrade, bool flag, void* extra) const {
    const SlotRequest request{component, definition, slot};
    const ScopedSlotRequest scoped(request);
    return create(component, definition, slot, upgrade, flag, extra);
  }
};

int32_t SelectSlotThunk(void* component, void* definition, uint16_t slot) {
  const auto* request = g_slot_request;
  if (request && slot < 4 && request->component == component && request->definition == definition &&
      request->slot == slot) {
    return slot;
  }
  return g_slot_selection->hook.call<int32_t>(component, definition, slot);
}

std::expected<std::shared_ptr<SlotSelection>, std::string> ResolveSlotSelection(
    const ModuleImage& server) {
  // Resolve the allocator's own slot-selection call before touching its code.
  auto target = ResolveSignature(server, "ability.select-slot");
  if (!target) {
    return std::unexpected(target.error());
  }
  if (auto shared = g_shared_slot_selection.lock()) {
    if (shared->target != *target) {
      return std::unexpected("ability slot selection belongs to another server module");
    }
    return shared;
  }

  // Publish the owner before enabling the detour; failure removes it again.
  auto selection = std::make_shared<SlotSelection>();
  selection->target = *target;
  selection->hook = safetyhook::create_inline(*target, reinterpret_cast<void*>(&SelectSlotThunk),
                                              safetyhook::InlineHook::StartDisabled);
  if (!selection->hook) {
    return std::unexpected("cannot create ability slot selection hook");
  }
  g_slot_selection = selection.get();
  if (!selection->hook.enable()) {
    return std::unexpected("cannot enable ability slot selection hook");
  }
  g_shared_slot_selection = selection;
  return selection;
}
#endif

}  // namespace

std::expected<CreateAbility, std::string> ResolveCreateAbility(const ModuleImage& server) {
  // Resolve the creation entry, wrapped in the slot selection on Windows.
  auto address = ResolveSignature(server, "ability.create-and-register");
  if (!address) {
    return std::unexpected(address.error());
  }
#if defined(_WIN32)
  auto selection = ResolveSlotSelection(server);
  if (!selection) {
    return std::unexpected(selection.error());
  }
  const auto native = reinterpret_cast<NativeCreateAbility>(*address);
  return CreateAbility([native, owner = *selection](void* component, void* definition,
                                                    uint16_t slot, uint64_t upgrade, bool flag,
                                                    void* extra) {
    return owner->Create(native, component, definition, slot, upgrade, flag, extra);
  });
#else
  return CreateAbility(reinterpret_cast<NativeCreateAbility>(*address));
#endif
}

}  // namespace modlock::gameinterop
