#include "modlock/gameinterop/vtable_slot_hook.h"

#include <mutex>
#include <unordered_map>
#include <utility>

#if defined(_WIN32)
#include <windows.h>
#endif

namespace modlock::gameinterop {
namespace {

// TableOf reads the dispatch table an object points at. The vptr is the first
// word of the object.
void** TableOf(void* instance) {
  return *static_cast<void***>(instance);
}

// WriteSlot stores one entry into a live dispatch table. A module's table sits
// in read-only image memory, so Windows grants write access for the store and
// puts the original protection back. Test fixtures own writable tables and
// need no grant.
bool WriteSlot(void** slot, void* value) {
#if defined(_WIN32)
  // Unprotect the slot and write it.
  DWORD previous = 0;
  if (::VirtualProtect(slot, sizeof(void*), PAGE_READWRITE, &previous) == 0) {
    return false;
  }
  *slot = value;

  // Restore the protection and flush the write.
  DWORD restored = 0;
  ::VirtualProtect(slot, sizeof(void*), previous, &restored);
  ::FlushInstructionCache(::GetCurrentProcess(), slot, sizeof(void*));
  return true;

#else
  // Other platforms write the slot directly.
  *slot = value;
  return true;
#endif
}

}  // namespace

struct VtableSlotHook::Link {
  // Stacks maps each hooked slot to its newest link. It is never destroyed, so
  // a hook held by a static object can still leave its stack at process exit.
  struct Stacks {
    std::mutex mutex;
    std::unordered_map<void**, Link*> newest;
  };

  static Stacks& All() {
    static auto* stacks = new Stacks;
    return *stacks;
  }

  // Displace sets the target this link's replacement calls through to.
  void Displace(void* target) {
    original.store(target, std::memory_order_release);
    if (forward != nullptr) {
      forward->store(target, std::memory_order_release);
    }
  }

  void** slot = nullptr;
  std::atomic<void*> original = nullptr;
  std::atomic<void*>* forward = nullptr;
  // older and newer are the links installed on this slot before and after this
  // one, or null at either end.
  Link* older = nullptr;
  Link* newer = nullptr;
};

VtableSlotHook::VtableSlotHook(std::unique_ptr<Link> link) : link_(std::move(link)) {}

VtableSlotHook::VtableSlotHook(VtableSlotHook&& other) noexcept = default;

VtableSlotHook& VtableSlotHook::operator=(VtableSlotHook&& other) noexcept {
  if (this != &other) {
    Restore();
    link_ = std::move(other.link_);
  }
  return *this;
}

VtableSlotHook::~VtableSlotHook() {
  Restore();
}

void* VtableSlotHook::Original() const {
  return link_ == nullptr ? nullptr : link_->original.load(std::memory_order_acquire);
}

std::expected<VtableSlotHook, std::string> VtableSlotHook::Install(void* instance, size_t slot,
                                                                   void* replacement,
                                                                   std::atomic<void*>* forward) {
  // Read the table the object points at.
  if (instance == nullptr || replacement == nullptr) {
    return std::unexpected("vtable slot hook requires an object and a replacement target");
  }
  void** table = TableOf(instance);
  if (table == nullptr) {
    return std::unexpected("object carries a null vtable pointer");
  }

  // Publish the original before a call can reach the replacement.
  auto& stacks = Link::All();
  const std::lock_guard lock(stacks.mutex);
  void* const retained = forward == nullptr ? nullptr : forward->load(std::memory_order_acquire);
  auto link = std::make_unique<Link>();
  link->slot = &table[slot];
  link->forward = forward;
  link->Displace(table[slot]);
  if (!WriteSlot(link->slot, replacement)) {
    if (forward != nullptr) {
      forward->store(retained, std::memory_order_release);
    }
    return std::unexpected("dispatch table slot " + std::to_string(slot) +
                           " could not be made writable");
  }

  // Stack the link on the slot's newest one.
  auto& newest = stacks.newest[link->slot];
  link->older = newest;
  if (link->older != nullptr) {
    link->older->newer = link.get();
  }
  newest = link.get();
  return VtableSlotHook(std::move(link));
}

void VtableSlotHook::Restore() {
  // Leave a restored or moved-from hook alone.
  if (link_ == nullptr) {
    return;
  }
  auto& stacks = Link::All();
  const std::lock_guard lock(stacks.mutex);

  // Send calls past this hook: through the newer one, or through the table when
  // this is the newest.
  void* const original = link_->original.load(std::memory_order_acquire);
  if (link_->newer != nullptr) {
    link_->newer->Displace(original);
    link_->newer->older = link_->older;
  } else {
    WriteSlot(link_->slot, original);
    if (link_->older != nullptr) {
      stacks.newest[link_->slot] = link_->older;
    } else {
      stacks.newest.erase(link_->slot);
    }
  }

  // Unlink it from the older one.
  if (link_->older != nullptr) {
    link_->older->newer = link_->newer;
  }
  link_.reset();
}

}  // namespace modlock::gameinterop
