#include "modlock/gameinterop/keyvalues.h"

#include <cctype>
#include <cstring>

#if defined(_WIN32)
#include <windows.h>
#endif

#include "live_memory.h"

namespace modlock::gameinterop {
namespace {

// kStringTokenSeed is STRINGTOKEN_MURMURHASH_SEED from
// tier0/utlstringtoken.h.
constexpr std::uint32_t kStringTokenSeed = 0x31415926u;

// MurmurHash2 is the conventional 32-bit mix from tier1/generichash.cpp,
// transcribed byte-for-byte so the built names hash exactly as the game's.
std::uint32_t MurmurHash2(const unsigned char* data, size_t length, std::uint32_t seed) {
  // Mix the input four bytes at a time.
  constexpr std::uint32_t m = 0x5bd1e995u;
  constexpr int r = 24;
  std::uint32_t h = seed ^ static_cast<std::uint32_t>(length);
  size_t position = 0;
  while (length - position >= 4) {
    // Mix in each four-byte block.
    auto k = ReadAt<std::uint32_t>(data, position);
    k *= m;
    k ^= k >> r;
    k *= m;
    h *= m;
    h ^= k;
    position += 4;
  }

  // Mix the remaining bytes and finish.
  const size_t remaining = length - position;
  if (remaining == 3) {
    h ^= static_cast<std::uint32_t>(data[position + 2]) << 16;
  }
  if (remaining >= 2) {
    h ^= static_cast<std::uint32_t>(data[position + 1]) << 8;
  }
  if (remaining >= 1) {
    h ^= data[position];
    h *= m;
  }
  h ^= h >> 13;
  h *= m;
  h ^= h >> 15;
  return h;
}

struct RawKeyValues3 {
  std::uint64_t metadata;
  std::uint64_t data;
};

static_assert(sizeof(RawKeyValues3) == 16);

// KeyValues3 metadata: external storage (bit 0), free-array-memory (bit 1),
// TypeEx (bits 2-9), SubType (bits 10-17), cluster element (bits 18-33) and
// the inline array count (bits 34-38). The September 2026 updates dropped
// the 8-bit flags field that sat after SubType, moving the cluster element
// from bit 26 to 18 and the array count from bit 42 to 34: server.dll and
// client.dll of build 6723 write the count with shl 0x22 under the mask
// 0xffffff83ffffffff and read it with shr 0x22 / and 0x1f. A count written at
// bit 42 reads as zero, so colors and vectors silently become empty arrays.
constexpr int kArrayCountShift = 34;
constexpr std::uint64_t kTypeMask = 0xFFull << 2;
constexpr std::uint64_t kSubtypeMask = 0xFFull << 10;
constexpr std::uint64_t kFreeArrayMemoryMask = 1ull << 1;
constexpr std::uint64_t kArrayCountMask = 0x1Full << kArrayCountShift;
constexpr std::uint8_t kTypeNull = 1;
constexpr std::uint8_t kTypeBool = 2;
constexpr std::uint8_t kTypeInt = 3;
constexpr std::uint8_t kTypeDouble = 5;
constexpr std::uint8_t kTypeStringExternal = 0x26;
constexpr std::uint8_t kTypeArrayFloat32 = 0x48;
constexpr std::uint8_t kTypeArrayUint8Short = 0x88;
constexpr std::uint8_t kSubtypeBool8 = 13;
constexpr std::uint8_t kSubtypeInt32 = 20;
constexpr std::uint8_t kSubtypeFloat32 = 24;
constexpr std::uint8_t kSubtypeString = 26;
constexpr std::uint8_t kSubtypeColor32 = 28;
constexpr size_t kEntityKeyValuesSize = 56;

std::uint8_t RawType(const RawKeyValues3& value) {
  return static_cast<std::uint8_t>((value.metadata >> 2) & 0xFFu);
}

void SetFreshMetadata(RawKeyValues3& value, std::uint8_t type, std::uint8_t subtype,
                      std::uint8_t array_count = 0) {
  // Clear the type fields and set the fresh ones.
  value.metadata &= ~(kTypeMask | kSubtypeMask | kFreeArrayMemoryMask | kArrayCountMask);
  value.metadata |= static_cast<std::uint64_t>(type) << 2;
  value.metadata |= static_cast<std::uint64_t>(subtype) << 10;
  value.metadata |= static_cast<std::uint64_t>(array_count) << kArrayCountShift;
  value.data = 0;
}

// PackColor lays color out as the game's Color does: red in the lowest byte
// and alpha in the highest.
std::uint32_t PackColor(const KeyValueColor& color) {
  return static_cast<std::uint32_t>(color.red) | (static_cast<std::uint32_t>(color.green) << 8) |
         (static_cast<std::uint32_t>(color.blue) << 16) |
         (static_cast<std::uint32_t>(color.alpha) << 24);
}

std::expected<void, std::string> SetFreshRawValue(RawKeyValues3& target,
                                                  const EntityKeyValue& pair) {
  if (RawType(target) != kTypeNull) {
    return std::unexpected("keyvalues member '" + std::string(pair.key) +
                           "' was not freshly allocated");
  }
  return std::visit(
      [&](const auto& value) -> std::expected<void, std::string> {
        using T = std::decay_t<decltype(value)>;
        if constexpr (std::is_same_v<T, bool>) {
          SetFreshMetadata(target, kTypeBool, kSubtypeBool8);
          target.data = value ? 1 : 0;
        } else if constexpr (std::is_same_v<T, int>) {
          SetFreshMetadata(target, kTypeInt, kSubtypeInt32);
          target.data = static_cast<std::uint64_t>(static_cast<std::int64_t>(value));
        } else if constexpr (std::is_same_v<T, float>) {
          SetFreshMetadata(target, kTypeDouble, kSubtypeFloat32);
          const double converted = value;
          std::memcpy(&target.data, &converted, sizeof(converted));
        } else if constexpr (std::is_same_v<T, std::string_view>) {
          if (value.data() == nullptr) {
            return std::unexpected("keyvalues string for '" + std::string(pair.key) +
                                   "' has no storage");
          }
          SetFreshMetadata(target, kTypeStringExternal, kSubtypeString);
          target.data = reinterpret_cast<std::uintptr_t>(value.data());
        } else if constexpr (std::is_same_v<T, KeyValueColor>) {
          const std::uint8_t count = value.alpha == 255 ? 3 : 4;
          SetFreshMetadata(target, kTypeArrayUint8Short, kSubtypeColor32, count);
          target.data = PackColor(value);
        } else if constexpr (std::is_same_v<T, KeyValueVector>) {
          // AllocArray<float32>(..., KV3_ARRAY_ALLOC_EXTERN) stores a borrowed
          // contiguous triple. The caller retains pairs through queued creation.
          static_assert(sizeof(KeyValueVector) == 3 * sizeof(float));
          static_assert(offsetof(KeyValueVector, y) == sizeof(float));
          static_assert(offsetof(KeyValueVector, z) == 2 * sizeof(float));
          SetFreshMetadata(target, kTypeArrayFloat32, kSubtypeFloat32, 3);
          target.data = reinterpret_cast<std::uintptr_t>(&value.x);
        }
        return {};
      },
      pair.value);
}

// SetMember creates pair's member in ekv and writes its value there.
std::expected<void, std::string> SetMember(const KeyValuesCalls& calls, void* ekv,
                                           const EntityKeyValue& pair) {
  const auto name = MakeMemberName(pair.key);
  void* member = calls.set_key_value(ekv, &name, 0);
  if (member == nullptr) {
    return std::unexpected("CEntityKeyValues could not create member '" + std::string(pair.key) +
                           "'");
  }
  return SetFreshRawValue(*static_cast<RawKeyValues3*>(member), pair);
}

// CallSetter gives value to pair's typed setter, which kind names, or says that
// it is unresolved.
template <typename Setter, typename Value>
std::expected<void, std::string> CallSetter(Setter* setter, std::string_view kind, void* ekv,
                                            const EntityKeyValue& pair, Value value) {
  if (setter == nullptr) {
    return std::unexpected("keyvalues setter for '" + std::string(pair.key) +
                           "' is unresolved: 'entity-keyvalues." + std::string(kind) + "'");
  }
  const auto name = MakeMemberName(pair.key);
  setter(ekv, &name, value);
  return {};
}

// SetTyped sets pair in ekv through the setter for its type.
std::expected<void, std::string> SetTyped(const KeyValuesCalls& calls, void* ekv,
                                          const EntityKeyValue& pair) {
  return std::visit(
      [&](const auto& value) {
        using T = std::decay_t<decltype(value)>;
        if constexpr (std::is_same_v<T, bool>) {
          return CallSetter(calls.set_bool, "set-bool", ekv, pair, value ? 1 : 0);
        } else if constexpr (std::is_same_v<T, int>) {
          return CallSetter(calls.set_int, "set-int", ekv, pair, value);
        } else if constexpr (std::is_same_v<T, float>) {
          return CallSetter(calls.set_float, "set-float", ekv, pair, value);
        } else if constexpr (std::is_same_v<T, std::string_view>) {
          return CallSetter(calls.set_string, "set-string", ekv, pair, std::string(value).c_str());
        } else if constexpr (std::is_same_v<T, KeyValueColor>) {
          return CallSetter(calls.set_color, "set-color", ekv, pair, PackColor(value));
        } else {
          static_assert(std::is_same_v<T, KeyValueVector>);
          const float xyz[3] = {value.x, value.y, value.z};
          return CallSetter(calls.set_vector, "set-vector", ekv, pair, xyz);
        }
      },
      pair.value);
}

// Construct returns new empty key values, through the injected factory when
// there is one and the game's own allocator and constructor otherwise.
std::expected<void*, std::string> Construct(const KeyValuesCalls& calls) {
  void* ekv = nullptr;
  if (calls.create_key_values != nullptr) {
    ekv = calls.create_key_values();
  } else if (calls.allocate != nullptr && calls.construct_key_values != nullptr &&
             calls.set_key_value != nullptr) {
    void* storage = calls.allocate(kEntityKeyValuesSize);
    if (storage == nullptr) {
      return std::unexpected("CEntityKeyValues allocation returned null");
    }
    ekv = calls.construct_key_values(storage, nullptr, 0);
  } else {
    return std::unexpected(
        "keyvalues construction is unresolved; require the complete native "
        "allocate/construct/set-key-value surface");
  }
  if (ekv == nullptr) {
    return std::unexpected("CEntityKeyValues construction returned null");
  }
  return ekv;
}

}  // namespace

MemberName MakeMemberName(std::string_view key) {
  // HashStringWithBuffer lowercases into a buffer before hashing
  // (tier0/utlstringtoken.h), so the token is case-insensitive.
  std::string lowered(key);
  for (char& c : lowered) {
    c = static_cast<char>(std::tolower(static_cast<unsigned char>(c)));
  }
  return MemberName{
      .hash = MurmurHash2(reinterpret_cast<const unsigned char*>(lowered.data()), lowered.size(),
                          kStringTokenSeed),
      .symbol = kMemberNameInvalidSymbol,
      .string = key.data(),
  };
}

std::expected<KeyValuesCalls, std::string> ResolveKeyValuesCalls(const ModuleImage& image) {
  // Resolve each raw keyvalues call by signature.
  KeyValuesCalls calls;

  // Fill every call, or fail at the first missing one.
  const SignatureCall signatures[] = {
      {"entity-keyvalues.allocate", &calls.allocate},
      {"entity-keyvalues.construct", &calls.construct_key_values},
      {"entity-keyvalues.set-key-value", &calls.set_key_value},
  };
  auto resolved = ResolveSignatures(image, signatures);
  if (!resolved) {
    return std::unexpected(resolved.error());
  }
  return calls;
}

void* AllocateEmptyEntityKeyValues() {
#if defined(_WIN32)
  // Find tier0's allocator.
  HMODULE tier0 = GetModuleHandleW(L"tier0.dll");
  if (tier0 == nullptr) {
    return nullptr;
  }
  auto mem_alloc = reinterpret_cast<void* (*)(size_t)>(GetProcAddress(tier0, "MemAlloc_AllocFunc"));
  auto mem_free = reinterpret_cast<void (*)(void*)>(GetProcAddress(tier0, "MemAlloc_FreeFunc"));
  if (mem_alloc == nullptr || mem_free == nullptr) {
    return nullptr;
  }

  // Allocate zeroed storage.
  void* storage = mem_alloc(kEntityKeyValuesSize);
  if (storage != nullptr) {
    std::memset(storage, 0, kEntityKeyValuesSize);
  }
  return storage;
#else
  return nullptr;
#endif
}

void FreeEmptyEntityKeyValues(void* key_values) {
  // Free through tier0's allocator.
  if (key_values == nullptr) {
    return;
  }
#if defined(_WIN32)
  HMODULE tier0 = GetModuleHandleW(L"tier0.dll");
  if (tier0 == nullptr) {
    return;
  }
  auto mem_free = reinterpret_cast<void (*)(void*)>(GetProcAddress(tier0, "MemAlloc_FreeFunc"));
  if (mem_free != nullptr) {
    mem_free(key_values);
  }
#else
  (void)key_values;
#endif
}

std::expected<void*, std::string> BuildEntityKeyValues(const KeyValuesCalls& calls,
                                                       std::span<const EntityKeyValue> pairs) {
  const auto ekv = Construct(calls);
  if (!ekv) {
    return ekv;
  }
  const auto set = calls.create_key_values != nullptr ? &SetTyped : &SetMember;
  for (const auto& pair : pairs) {
    if (auto applied = set(calls, *ekv, pair); !applied) {
      return std::unexpected(applied.error());
    }
  }
  return ekv;
}

}  // namespace modlock::gameinterop
