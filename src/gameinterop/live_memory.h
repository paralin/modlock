#pragma once

#include <cstddef>
#include <cstring>

namespace modlock::gameinterop {

// These copy a live entity, the game's class tables or its code, which stay
// mapped while they are read. ReadNative checks memory that may not be.

// ReadAt copies the T at offset bytes into base, which needs no alignment.
template <typename T>
inline T ReadAt(const void* base, size_t offset = 0) {
  T value{};
  std::memcpy(&value, static_cast<const unsigned char*>(base) + offset, sizeof(value));
  return value;
}

// WriteAt copies value to offset bytes into base.
template <typename T>
inline void WriteAt(void* base, size_t offset, const T& value) {
  std::memcpy(static_cast<unsigned char*>(base) + offset, &value, sizeof(value));
}

// ReadLive is a BoundedReader for memory known to be mapped.
inline bool ReadLive(const void* source, void* out, size_t size) {
  std::memcpy(out, source, size);
  return true;
}

}  // namespace modlock::gameinterop
