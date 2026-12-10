#include "modlock/gameinterop/ability_definitions.h"

#include <array>
#include <cstdio>
#include <cstring>
#include <limits>
#include <mutex>

#include "modlock/gameinterop/entity_abi.h"

namespace modlock::gameinterop {

std::expected<int32_t, std::string> AbilityDefinitions::ScopeValue(void* schema, Scope scope) {
  // Read the enumerator's number from the schema.
  struct Named {
    const char* enumerator;
    std::once_flag logged;
  };

  static std::array<Named, 3> names{{
      {.enumerator = "SUBCLASS_SCOPE_MODIFIERS"},
      {.enumerator = "SUBCLASS_SCOPE_NPC_UNITS"},
      {.enumerator = "SUBCLASS_SCOPE_ABILITIES"},
  }};
  auto& named = names.at(static_cast<size_t>(scope));
  auto value = SchemaEnumValueOf(schema, "server.dll", "EntitySubclassScope_t", named.enumerator);
  if (value && (*value < 0 || *value > std::numeric_limits<int32_t>::max())) {
    value = std::unexpected("EntitySubclassScope_t." + std::string(named.enumerator) +
                            " is out of range");
  }
  if (!value) {
    std::call_once(named.logged, [&] {
      std::fprintf(stderr, "[modlock] subclass scope unresolved: %s\n", value.error().c_str());
    });
    return std::unexpected(value.error());
  }
  return static_cast<int32_t>(*value);
}

std::expected<AbilityDefinitions, std::string> AbilityDefinitions::Resolve(
    const ModuleImage& server, void* schema, Scope scope) {
  // LookupVDataByHash takes the scope and the name's hash. The Windows
  // implementation consumes EDX as a 32-bit hash, including its high bit.
  auto address = ResolveSignature(server, "vdata.lookup-by-hash");
  if (!address) {
    return std::unexpected(address.error());
  }
  auto value = ScopeValue(schema, scope);
  if (!value) {
    return std::unexpected(value.error());
  }
  return AbilityDefinitions(reinterpret_cast<Lookup>(*address), *value);
}

std::expected<AbilityDefinitions::Definition, std::string> AbilityDefinitions::Find(
    uint32_t subclass_id) const {
  // The lookup must hold the subclass.
  if (!lookup_ || !subclass_id) {
    return std::unexpected("ability definition lookup is unavailable");
  }
  auto* definition = static_cast<unsigned char*>(lookup_(scope_, subclass_id));
  if (!definition) {
    return std::unexpected("ability subclass is absent from the current engine");
  }

  // CEntitySubclassVDataBase: scope at +8, interned name at +16 and disabled
  // flag at +0x2a. The lookup itself checks scope; repeat it before reading the
  // SDK header so a result from another scope is never treated as this one's.
  int32_t scope = 0;
  const char* name = nullptr;
  std::memcpy(&scope, definition + 8, sizeof(scope));
  std::memcpy(&name, definition + 16, sizeof(name));
  if (scope != scope_ || !name) {
    return std::unexpected("ability definition header is invalid");
  }
  std::string copied;
  for (size_t i = 0; i < 256; ++i) {
    const char c = name[i];
    if (!c) {
      if (copied.empty()) {
        return std::unexpected("ability definition name is empty");
      }
      return Definition{std::move(copied), definition[0x2a] != 0, definition};
    }
    // Definition identifiers are not display text or console command strings.
    if (!((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' ||
          c == '/' || c == '-')) {
      return std::unexpected("ability definition name is not an identifier");
    }
    copied.push_back(c);
  }
  return std::unexpected("ability definition name exceeds 255 bytes");
}

}  // namespace modlock::gameinterop
