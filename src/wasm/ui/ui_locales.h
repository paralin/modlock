#pragma once

#include <string_view>

#include "src/wasm/ui/ui.pb.h"
#include "wasm/ui/locales.h"

namespace modlock::wasm {

// HasModLocaleToken reports whether node references any key defined in
// locales (in its token, tooltip, or layout bindings).
bool HasModLocaleToken(const ui::Node& node, const LocaleCatalog& locales);

// ResolveNodeLocales rewrites every mod-catalog token in node for language,
// leaving stock game tokens (such as #Citadel_*) untouched for Panorama.
void ResolveNodeLocales(ui::Node& node, const LocaleCatalog& locales, std::string_view language);

}  // namespace modlock::wasm
