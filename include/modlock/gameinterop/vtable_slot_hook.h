#pragma once

#include <atomic>
#include <cstddef>
#include <expected>
#include <memory>
#include <string>

#include "modlock/export.h"

namespace modlock::gameinterop {

// VtableSlotHook redirects one entry of a live dispatch table to a replacement
// target and reports the displaced original. It patches the entry inside the
// table the object already dispatches through, so slots modlock never names keep
// dispatching exactly as the module built them - including slots past any
// index modlock knows about. The table belongs to the class, so every instance
// sharing it dispatches through the replacement; the engine interfaces modlock
// hooks are process singletons. The module's table must outlive the hook.
//
// Several hooks may stack on one slot, each calling through to the one before
// it, and may be destroyed in any order. Destroying the newest writes its
// original back into the table. Destroying an older one leaves the table alone
// and gives its original to the hook installed after it, so no call reaches a
// destroyed hook's replacement through the stack. A call already inside a
// replacement when its hook is destroyed is the owner's to handle.
class MODLOCK_API VtableSlotHook {
 public:
  // Install patches slot of instance's dispatch table to replacement. The
  // slot index comes from the recorded memory database; a dispatch table
  // carries no length, so an out-of-range index cannot be detected here and
  // would corrupt the module. The error names the rejected shape.
  //
  // forward, when given, receives the displaced original before the entry is
  // patched, so a replacement called at once can already call through it. It
  // follows Original() while the hook lives and keeps its last value after. It
  // must outlive the hook.
  static std::expected<VtableSlotHook, std::string> Install(void* instance, size_t slot,
                                                            void* replacement,
                                                            std::atomic<void*>* forward = nullptr);

  VtableSlotHook(VtableSlotHook&& other) noexcept;
  VtableSlotHook& operator=(VtableSlotHook&& other) noexcept;
  ~VtableSlotHook();

  // Original returns the target the replacement calls through to, or null once
  // the hook is restored. It changes when the hook installed before this one on
  // the same slot is destroyed.
  [[nodiscard]] void* Original() const;

  // Restore removes this hook from its slot, as destruction does. Idempotent.
  void Restore();

 private:
  // Link is this hook's place in its slot's stack. Its address stays the same
  // when the hook moves.
  struct Link;

  explicit VtableSlotHook(std::unique_ptr<Link> link);

  std::unique_ptr<Link> link_;
};

}  // namespace modlock::gameinterop
