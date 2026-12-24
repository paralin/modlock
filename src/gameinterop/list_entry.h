#pragma once

#include <cstdint>
#include <cstring>

namespace modlock::gameinterop {

// EntryPath leads from a register to a pointer that no register holds, such as
// the entity of one hit in a trace's list. With an offset register, the pointer
// is field bytes into the entry at [base + list] + offset. Without one, base
// points at the entry itself, and list is not used.
template <typename Context>
struct EntryPath {
  int32_t list = 0;
  uintptr_t Context::* offset = nullptr;
  int32_t field = 0;
};

// ReadEntry returns the pointer path leads to from base, or null when base, the
// list or the entry is null. A hook repeats a read the game has just made with
// it, so every address on the way is one the game has read too.
template <typename Context>
void* ReadEntry(const Context& context, uintptr_t base, const EntryPath<Context>& path) {
  const auto load = [](uintptr_t address) {
    uintptr_t value = 0;
    std::memcpy(&value, reinterpret_cast<const void*>(address), sizeof(value));
    return value;
  };

  auto entry = base;
  if (entry != 0 && path.offset != nullptr) {
    const auto list = load(entry + path.list);
    entry = list != 0 ? list + context.*path.offset : 0;
  }

  return entry != 0 ? reinterpret_cast<void*>(load(entry + path.field)) : nullptr;
}

}  // namespace modlock::gameinterop
