#pragma once

#include <cstdint>
#include <filesystem>
#include <functional>
#include <map>
#include <memory>
#include <set>
#include <string>
#include <string_view>
#include <vector>

#include "modlock/wasm_host.h"
#include "modlock/wasm_settings.h"
#include "wasm/core/mod_log.h"
#include "wasm/game/game.h"
#include "wasm/runtime/runtime.h"
#include "wasm/ui/ui_documents.h"

namespace modlock::wasm {

class WasmPlugin;

// ModSet selects the mods a host feature applies to, from an environment
// variable: "all", or mod names or slugs separated by commas. Unset or empty
// selects none, so the feature stays off unless someone asks for it.
struct ModSet {
  bool all = false;
  std::set<std::string, std::less<>> mods;

  // FromEnvironment reads the variable named variable.
  static ModSet FromEnvironment(const char* variable);

  // Selects reports whether the mod named name or built as slug is selected.
  bool Selects(std::string_view name, std::string_view slug) const {
    return all || mods.contains(name) || mods.contains(slug);
  }
};

// Mods is what a host's mods share: the runtime, the interpreter modules'
// directory, the game's services, the observers and the running mods by name.
struct Mods {
  wasm::Runtime runtime;
  std::filesystem::path interpreters;
  wasm::GameServices game;
  wasm::UiDocuments documents;
  std::vector<WasmHostObserver*> observers;
  std::map<std::string, WasmPlugin*, std::less<>> plugins;
  // extensions holds the services the host provides, by name.
  std::map<std::string, WasmExtension, std::less<>> extensions;
  // late_extensions holds the services the host answers in a later frame,
  // by name.
  std::map<std::string, WasmLateExtension, std::less<>> late_extensions;
  // settings keeps players' settings: kept unless the host was given a
  // keeper.
  FileSettings kept;
  WasmSettings* settings = &kept;
  // metrics receives players' metric totals; without one, each mod logs
  // them.
  WasmMetrics* metrics = nullptr;
  // files holds a directory per mod for the files mods write, or is empty
  // when the host keeps none.
  std::filesystem::path files;
  // budgets selects the mods whose frames carry a budget, from
  // MODLOCK_FRAME_BUDGET. A mod it leaves out gets frames without one, so
  // its library's tasks run to their end in the frame they resume.
  ModSet budgets = ModSet::FromEnvironment("MODLOCK_FRAME_BUDGET");
  // workers selects the mods that may start workers, from MODLOCK_WORKERS.
  // A call to kWorkerService from any other mod finds no provider, and its
  // library runs the work inline instead.
  ModSet workers = ModSet::FromEnvironment("MODLOCK_WORKERS");
  // roles holds each mod's roles table by mod name, the empty name serving
  // every mod without its own, and roles_revision counts their changes.
  std::map<std::string, players::RolesTable, std::less<>> roles;
  uint64_t roles_revision = 0;
  // languages maps each player slot to its normalized BCP-47 language tag
  // reported via modlocklang (defaulting to "en"), and languages_revision
  // counts their changes.
  std::map<int32_t, std::string> languages;
  uint64_t languages_revision = 0;

  // logs holds the log of each build that ran, by slug.
  std::map<std::string, std::shared_ptr<ModLog>, std::less<>> logs;

  // Log returns the log every instance of the build named slug writes to. It
  // stays for the host's life, so loading a mod again earns it no new budget.
  std::shared_ptr<ModLog> Log(const std::string& slug) {
    auto& log = logs[slug];
    if (!log) {
      log = std::make_shared<ModLog>();
    }
    return log;
  }

  // Language returns slot's effective normalized BCP-47 language tag ("en"
  // when none has been reported).
  std::string_view Language(int32_t slot) const {
    const auto it = languages.find(slot);
    return it == languages.end() || it->second.empty() ? std::string_view("en")
                                                       : std::string_view(it->second);
  }

  // Notify calls report with each observer. An observer may stop observing
  // from its callback.
  template <typename Report>
  void Notify(const Report& report) {
    for (auto* observer : std::vector(observers)) {
      report(*observer);
    }
  }
};

}  // namespace modlock::wasm
