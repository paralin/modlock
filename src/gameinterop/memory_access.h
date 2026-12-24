#pragma once

#include <cstddef>
#include <cstring>
#include <type_traits>

namespace modlock::gameinterop {

// ReadAt copies the T stored offset bytes into base, which must be readable
// there. The copy carries no alignment or aliasing requirement.
template <typename T>
T ReadAt(const void* base, size_t offset = 0) {
  static_assert(std::is_trivially_copyable_v<T>);
  T value;
  std::memcpy(&value, static_cast<const std::byte*>(base) + offset, sizeof(value));
  return value;
}

// ReadInto fills target from offset bytes into base, for a field that already
// exists.
template <typename T>
void ReadInto(T& target, const void* base, size_t offset = 0) {
  target = ReadAt<T>(base, offset);
}

// WriteAt copies value to offset bytes into base, which must be writable there.
template <typename T>
void WriteAt(void* base, size_t offset, const T& value) {
  static_assert(std::is_trivially_copyable_v<T>);
  std::memcpy(static_cast<std::byte*>(base) + offset, &value, sizeof(value));
}

// ReadMapped is a BoundedReader for memory the caller knows is mapped, such as
// a live entity or the engine's class tables. It copies without a fault guard.
inline bool ReadMapped(const void* source, void* out, size_t size) {
  std::memcpy(out, source, size);
  return true;
}

}  // namespace modlock::gameinterop
