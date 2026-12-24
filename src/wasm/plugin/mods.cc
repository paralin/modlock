//go:build deps_only

#include "wasm/plugin/mods.h"

#include <cstdlib>
#include <ranges>

namespace modlock::wasm {

ModSet ModSet::FromEnvironment(const char* variable) {
  ModSet set;
  const char* value = std::getenv(variable);
  if (value == nullptr) {
    return set;
  }

  // Take "all", or each name between the commas.
  for (const auto part : std::string_view(value) | std::views::split(',')) {
    const std::string_view name(part.begin(), part.end());
    if (name == "all") {
      set.all = true;
    } else if (!name.empty()) {
      set.mods.emplace(name);
    }
  }
  return set;
}

}  // namespace modlock::wasm
