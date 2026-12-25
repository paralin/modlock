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

#include "modlock/engine_host.h"
#include "modlock/wasm_host.h"
#include "modlock/wasm_settings.h"
#include "src/wasm/players/players.pb.h"
#include "wasm/core/files.h"
#include "wasm/host_service.gen.h"
#include "wasm/players/player_scope.h"
#include "wasm/runtime/build.h"
#include "wasm/runtime/game.h"
#include "wasm/runtime/mod_log.h"
#include "wasm/runtime/instance.h"
#include "wasm/runtime/runtime.h"
#include "wasm/ui/ui.h"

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
  Runtime runtime;
  std::filesystem::path interpreters;
  GameHost game;
  UiDocuments documents;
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
  // logs holds each build's log budget by slug for the life of the host.
  std::map<std::string, std::shared_ptr<ModLog>, std::less<>> logs;

  // Log returns the log budget for slug, creating it on first use.
  std::shared_ptr<ModLog> Log(const std::string& slug) {
    auto& log = logs[slug];
    if (!log) {
      log = std::make_shared<ModLog>();
    }
    return log;
  }

  // languages maps each player slot to its normalized BCP-47 language tag
  // reported via modlocklang (defaulting to "en"), and languages_revision
  // counts their changes.
  std::map<int32_t, std::string> languages;
  uint64_t languages_revision = 0;

  // Language returns slot's effective normalized BCP-47 language tag ("en"
  // when none has been reported).
  std::string_view Language(int32_t slot) const {
    const auto it = languages.find(slot);
    return it == languages.end() || it->second.empty() ? std::string_view("en")
                                                       : std::string_view(it->second);
  }

  // Notify calls event on each observer. An observer may stop observing from
  // its callback.
  template <typename... Params, typename... Args>
  void Notify(void (WasmHostObserver::*event)(Params...), const Args&... args) {
    for (auto* observer : std::vector(observers)) {
      (observer->*event)(args...);
    }
  }
};

// LoadedMod is what a plugin's parts share of its mod: its names and build,
// the running instance and the events that reach it, and the players it
// serves. The plugin owns it, and it outlives the parts. Everything runs on
// the engine thread.
struct LoadedMod {
  // host outlives the mod.
  Mods& host;
  // name names this running instance and slug its build; they differ when
  // one build runs as several instances.
  const std::string name;
  const std::string slug;
  // engine outlives the mod; the host owns it.
  EngineHost* const engine;
  // log bounds what this build adds to the server log.
  std::shared_ptr<ModLog> log;
  // events delivers events to the running instance.
  ModClient events;
  // build is the running build, and instance runs it, or is null while the
  // mod is stopped.
  Build build;
  std::unique_ptr<Instance> instance;
  // wants is the running instance's start answer: the events it consumes.
  StartResult wants;
  // scope is the players the mod serves, across instances.
  PlayerScope scope;

  // GameOpen reports whether the engine opened a game; a check opens none,
  // so its mod hears no game and reaches none.
  bool GameOpen() const { return engine && engine->Opened(); }

  // WithoutGame reports whether the host runs mods with no game.
  bool WithoutGame() const { return engine && engine->WithoutGame(); }

  // WorldOpen reports whether the engine runs a world, with or without a game.
  bool WorldOpen() const { return GameOpen() || WithoutGame(); }

  // Files returns the mod's files: those it wrote over those the running
  // build ships.
  ModFiles Files() const {
    return {.written = host.files.empty() ? host.files : host.files / slug, .data = build.data};
  }

  // Tell reports event of this mod to the host's observers.
  template <typename... Params, typename... Args>
  void Tell(void (WasmHostObserver::*event)(std::string_view, Params...),
            const Args&... args) const {
    host.Notify(event, name, args...);
  }

  // Log writes one line to the server log under the mod's name.
  void Log(std::string_view text) const;
};

}  // namespace modlock::wasm
