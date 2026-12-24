#pragma once

#include <windows.h>

#include <string>
#include <string_view>

#include "try.h"

namespace modlock::host_app {

// PatchImport points module's import address table entry for the function
// that dll exports as name, or as ordinal when module imports it by ordinal,
// at replacement. It returns the function the entry held before. Pass ordinal
// 0 to match by name only. The patch lasts for the module's lifetime.
[[nodiscard]] Result<void*> PatchImport(HMODULE module, std::string_view dll, std::string_view name,
                                        WORD ordinal, void* replacement);

}  // namespace modlock::host_app
