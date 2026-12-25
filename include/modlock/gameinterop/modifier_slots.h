#pragma once

#include <cstddef>
#include <cstdint>
#include <expected>
#include <memory>
#include <optional>
#include <span>
#include <string>
#include <vector>

#include "modlock/export.h"
#include "modlock/gameinterop/game_symbols.h"

namespace modlock::gameinterop {

// ModifierKind is what a client tells two modifiers apart by: the modifier
// property of the entity that carries it, and its definition. Neither is
// followed, only compared.
struct ModifierKind {
  const void* property = nullptr;
  uint32_t subclass = 0;

  bool operator==(const ModifierKind&) const = default;
};

// ModifierSlots chooses which slot of the ActiveModifiers string table a new
// modifier takes, so that no client loses it.
//
// A client reads the changed slots of an update in index order. When it meets a
// new modifier while the entity still carries one of the same kind that does
// not stack, it refreshes the old one and creates nothing. It then removes the
// old one at the old one's own slot, and the new one is lost. In the old one's
// slot, the client removes the old and creates the new in one step.
//
// The game gives a new modifier the slot that was freed last. For kKept seconds
// after a slot is freed, ModifierSlots keeps it for the kind that left it, and
// gives any other kind the slot the game would have given without the kept
// ones. After that the slot is as free as any other, whether or not its entity
// still exists.
class MODLOCK_API ModifierSlots {
 public:
  // kKept is how many seconds of simulation time a freed slot is kept. A client
  // that receives a loss and a return later than that in one update can still
  // lose the modifier.
  static constexpr float kKept = 1;

  // kScanned is the most free slots one choice looks at.
  static constexpr size_t kScanned = 512;

  // kGrowth is how many slots this may add to a table whose free slots are all
  // kept, and kFull is the table size from which it adds none. The game allows
  // 4096 and drops a modifier beyond them. Past either limit the game's own
  // choice stands.
  static constexpr size_t kGrowth = 512;
  static constexpr size_t kFull = 3072;

  // Choose returns the position in free of the slot kind takes at time now, or
  // no value for a slot the table has to add. free is not empty and holds slots
  // in the order they were freed, so the scan ends at the first one from the
  // back that is no longer kept.
  [[nodiscard]] std::optional<size_t> Choose(const ModifierKind& kind,
                                             std::span<const int32_t> free, float now);

  // Assign records that kind took slot. added is true for a slot the table has
  // just added. When the table held that slot before, a new world has started
  // it over.
  void Assign(int32_t slot, const ModifierKind& kind, bool added);

  // Free records that slot was freed at time now.
  void Free(int32_t slot, float now);

 private:
  // Slot is the kind that held a slot last and when it left.
  struct Slot {
    ModifierKind kind;
    float freed = -kKept;
  };

  std::vector<Slot> table_;
  // grown_ counts the slots added in this world.
  size_t grown_ = 0;
};

// ModifierSlotHook has the game give out slots as ModifierSlots chooses. Only
// the slots change, not the modifiers. While the server's clock cannot be read,
// the game chooses. Install before the first world and retain until the engine
// stops; only one hook may be installed.
class MODLOCK_API ModifierSlotHook {
 public:
  static std::expected<ModifierSlotHook, std::string> Install(const ModuleImage& server);
  ModifierSlotHook(ModifierSlotHook&&) noexcept;
  ModifierSlotHook& operator=(ModifierSlotHook&&) noexcept;
  ~ModifierSlotHook();

 private:
  struct Impl;
  explicit ModifierSlotHook(std::unique_ptr<Impl> impl);
  std::unique_ptr<Impl> impl_;
};

}  // namespace modlock::gameinterop
