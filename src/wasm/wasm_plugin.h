#pragma once

#include <chrono>
#include <cstdint>
#include <expected>
#include <filesystem>
#include <functional>
#include <map>
#include <memory>
#include <optional>
#include <set>
#include <string>
#include <string_view>
#include <unordered_map>
#include <utility>
#include <variant>
#include <vector>

#include "modlock/engine_host.h"
#include "modlock/gameinterop/movement_hook.h"
#include "modlock/plugin.h"
#include "modlock/wasm_host.h"
#include "modlock/wasm_settings.h"
#include "quake/player_movement.h"
#include "wasm/attendance.h"
#include "wasm/build.h"
#include "wasm/call_profile.h"
#include "wasm/convar_queries.h"
#include "wasm/definition_changes.h"
#include "wasm/files.h"
#include "wasm/frame_pacer.h"
#include "wasm/game.h"
#include "wasm/instance.h"
#include "wasm/locales.h"
#include "wasm/metrics.h"
#include "wasm/player_scope.h"
#include "wasm/runtime.h"
#include "wasm/service_calls.h"
#include "wasm/settings.h"
#include "wasm/stand_in_calls.h"
#include "wasm/ui.h"
#include "wasm/worker.h"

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

// PluginGame is one mod's game with the calls that reach its plugin: its log,
// its interface and the services the host provides.
class PluginGame final : public wasm::Game, public wasm::PluginCalls {
 public:
  PluginGame(WasmPlugin& plugin, Mods& host, EngineHost* engine);

  using Game::Calls;

  // Calls returns the parts that answer the mod's Host calls: the game's
  // modules and this plugin while a game is open, and only this plugin
  // without one, when every other call fails with kNoGame.
  wasm::HostCalls Calls(bool game_open);
  // StandInCalls returns the parts that answer them on a host without a game:
  // this plugin and what the stand-in player can see. The rest fail with
  // kNoGame.
  wasm::HostCalls StandInCalls();

 private:
  bool Serves(int32_t slot) const override;
  std::string Mod() const override;
  void Describe(wasm::players::PlayersResponse& players) override;
  std::expected<void, std::string> Log(const wasm::LogRequest& request) override;
  std::expected<void, std::string> Ui(const wasm::ui::UiRequest& request) override;
  std::expected<wasm::ServiceReply, std::string> CallService(
      const wasm::ServiceCall& request) override;
  std::expected<wasm::ServiceCallStarted, std::string> StartServiceCall(
      const wasm::StartServiceCallRequest& request) override;
  std::expected<wasm::players::ConvarQueryStarted, std::string> StartConvarQuery(
      const wasm::players::StartConvarQueryRequest& request) override;
  std::expected<wasm::settings::SettingResponse, std::string> PlayerSetting(
      const wasm::settings::PlayerSettingRequest& request) override;
  std::expected<void, std::string> SetPlayerSetting(
      const wasm::settings::SetPlayerSettingRequest& request) override;
  std::expected<void, std::string> AddMetric(
      const wasm::metrics::AddMetricRequest& request) override;
  std::expected<void, std::string> HoldReload(
      const wasm::abilities::HoldReloadRequest& request) override;
  std::expected<void, std::string> Handoff(const wasm::HandoffRequest& request) override;
  std::expected<wasm::HandedOffResponse, std::string> HandedOff() override;
  std::expected<void, std::string> PlayerHandoff(
      const wasm::HandoffPlayerRequest& request) override;
  std::expected<wasm::HandedOffResponse, std::string> PlayerHandedOff(
      const wasm::players::PlayerRequest& request) override;
  std::expected<wasm::ReadFileResponse, std::string> ReadFile(
      const wasm::ReadFileRequest& request) override;
  std::expected<wasm::ReadFileBytesResponse, std::string> ReadFileBytes(
      const wasm::ReadFileRequest& request) override;
  std::expected<void, std::string> WriteFile(const wasm::WriteFileRequest& request) override;
  std::expected<wasm::LocalizeResponse, std::string> Localize(
      const wasm::LocalizeRequest& request) override;
  void Impacted(const wasm::combat::ImpactEvent& event) override;

  // plugin_ owns the game; host_ holds the players' roles.
  WasmPlugin& plugin_;
  Mods& host_;
  // stand_in_ answers for the game on a host without one.
  wasm::StandInCalls stand_in_;
};

// WasmPlugin connects one sandboxed mod to the engine. Frames arrive through
// Tick. Player commands arrive as chat lines that start with a slash and as
// console commands the server receives; the game client rejects console
// commands it does not know, so chat is how players reach a mod. All of them
// run on the engine thread, as do the mod's host calls. A reload swaps the
// instance in place and starts it again; what the old instance placed in the
// game goes with it. While the running instance holds itself, a reload waits
// for its release.
class WasmPlugin final : public Plugin {
 public:
  // name names this running instance and slug its build.
  WasmPlugin(Mods& host, std::string name, std::string slug, const PluginContext& context)
      : host_(host),
        name_(std::move(name)),
        slug_(std::move(slug)),
        engine_(context.engine),
        check_only_(context.check_only),
        enforce_required_services_(context.enforce_required_services),
        mod_([this](const wasm::Call& call) { return Send(call); }),
        game_(*this, host, context.engine) {
    for (int i = 1; i < context.argc; ++i) {
      args_.emplace_back(context.argv[i]);
    }
  }

  ~WasmPlugin() override {
    host_.game.ScopeMovement(&scope_, {}, nullptr);
    if (auto found = host_.plugins.find(name_);
        found != host_.plugins.end() && found->second == this) {
      host_.plugins.erase(found);
    }
  }

  // Instantiate loads module, answering its host calls through this plugin.
  std::expected<std::unique_ptr<wasm::Instance>, std::string> Instantiate(
      std::span<const uint8_t> module);

  // Attach takes the first loaded instance and the build it runs.
  void Attach(std::unique_ptr<wasm::Instance> instance, Build build) {
    // Take the instance and the build it runs.
    instance_ = std::move(instance);
    path_ = std::move(build.path);
    module_ = std::move(build.module);
    source_ = std::move(build.source);
    manifest_ = std::move(build.manifest);
    collision_ = std::move(build.collision);
    game_.UseStepModule(std::move(build.step));
    data_ = std::move(build.data);
    if (!data_.empty()) {
      if (auto loaded = LocaleCatalog::Load(data_.parent_path()); loaded) {
        locales_ = std::move(*loaded);
      } else {
        locales_ = LocaleCatalog();
      }
    } else {
      locales_ = LocaleCatalog();
    }
    ui_.SetLocales(&locales_);
    tuned_ = false;
    Withdraw();
  }

  // Locales returns this mod's immutable localization catalog.
  const LocaleCatalog& Locales() const { return locales_; }

  // OnPlayerLanguageChanged re-projects slot's active HUD for language and
  // notifies the running instance.
  void OnPlayerLanguageChanged(int32_t slot, std::string_view language);

  // Reload replaces the running instance with build and starts it once the
  // old instance's bots have left, or keeps build for the first frame after
  // a held instance releases its hold.
  std::expected<void, std::string> Reload(Build build);

  // Hold keeps the running instance through reloads while held is true.
  void Hold(bool held);

  // Held reports whether the running instance keeps itself through reloads.
  bool Held() const { return held_; }

  // WantsFrames reports whether a running instance takes frame events.
  bool WantsFrames() const { return wants_.frames() && instance_; }

  // Handoff replaces the handoff state for the game, or for the player in
  // slot when slot is set: what the running build hands the next one. It
  // outlives instances, so a reload reads it back, but lives only in memory:
  // it ends when the mod stops or, for a player's, when the player leaves. A
  // bot keeps none.
  std::expected<void, std::string> Handoff(std::optional<int32_t> slot, std::string text);

  // HandedOff returns the handoff state for the game, or for the player in
  // slot when slot is set, or empty.
  std::string HandedOff(std::optional<int32_t> slot) const;

  // Scope limits the mod to scope. Each player it stops serving leaves it as
  // a disconnected player does, and the mod hears its new player list before
  // its next event.
  void Scope(WasmScope scope);

  // AssignTeams gives this instance the host's initial team assignments.
  std::expected<void, std::string> AssignTeams(const wasm::TeamAssignments& request) {
    return game_.AssignTeams(request);
  }

  // Scoped is the part of the server the mod serves.
  const PlayerScope& Scoped() const { return scope_; }

  // AskRestart restarts the running build in a new instance on the next
  // frame, while the plugin offers that: after the instance stopped or ran a
  // slow event. It reports whether the restart was offered.
  bool AskRestart();

  // HearRestart takes the players' restart command, "restartmod" for every
  // mod or "restartmod <mod>", and reports whether it restarts this mod.
  bool HearRestart(std::string_view line);

  // RequestRestart restarts the mod in a new instance on the next frame,
  // whether or not a restart is offered. While the running instance holds
  // itself the restart waits for the first frame after its release, unless
  // force is true. A request while one is pending is the same request; force
  // stops it waiting.
  void RequestRestart(bool force);

  // Restarting reports whether a requested restart waits for the next frame
  // or for the hold's release.
  bool Restarting() const {
    return std::holds_alternative<RestartAsked>(offer_) ||
           std::holds_alternative<RestartHeld>(offer_);
  }

  // Press delivers a press on a button the mod shows the player in slot.
  std::expected<void, std::string> Press(int32_t slot, std::string_view node);

  // Input delivers a change to an input the mod shows the player in slot:
  // line is the input's id, a space, and the value as UiTrees::Input reads
  // it.
  std::expected<void, std::string> Input(int32_t slot, std::string_view line);

  // Action delivers a press a layout the mod shows the player in slot sent:
  // line is the layout's id, the action and the payload as UiTrees::Action
  // reads them.
  std::expected<void, std::string> Action(int32_t slot, std::string_view line);

  // GameAction delivers a phase of a game action the mod's root follows for
  // the player in slot: line is the action and the phase as
  // UiTrees::GameAction reads them.
  std::expected<void, std::string> GameAction(int32_t slot, std::string_view line);

  // Overlay delivers the stock overlay that now holds the input of the
  // player in slot, while the mod's root follows overlays: line is the
  // overlay as UiTrees::Overlay reads it.
  std::expected<void, std::string> Overlay(int32_t slot, std::string_view line);

  // Placement delivers where the game of the player in slot placed the
  // mod's interface, while the mod's root follows placement: line is the
  // report as UiTrees::Placement reads it.
  std::expected<void, std::string> Placement(int32_t slot, std::string_view line);

  // Window forwards a client UI list-window request from slot to the mod owning
  // the list; line is parsed by UiTrees::Window.
  std::expected<void, std::string> Window(int32_t slot, std::string_view line);

  // Serve delivers one call to a service the mod serves and returns its answer.
  std::expected<std::string, std::string> Serve(const wasm::ServiceCall& call);

  // Command offers the mod a console command the player in slot sent, a
  // press of one of its buttons included, and reports whether the mod took
  // it. The game's own commands reach it through the engine; the host's
  // controller sends others in the player's name.
  bool Command(int32_t slot, std::string_view line);

  // Log writes one line to the server log under the mod's name.
  void Log(std::string_view text);

  // Show reports a message the mod shows a player on a host without a game.
  void Show(const WasmMessage& message);

  // ApplyUi changes the interface the mod shows one player.
  std::expected<void, std::string> ApplyUi(const wasm::ui::UiRequest& request);

  // CallService answers the mod's call to a service the host provides.
  std::expected<wasm::ServiceReply, std::string> CallService(const wasm::ServiceCall& call);

  // StartServiceCall starts the mod's call to a service the host provides,
  // which a later frame ends with a ServiceReplied event. The service
  // kWorkerService is the mod's own compute worker: the call's method names
  // the file of the worker's script and its payload is the request.
  std::expected<wasm::ServiceCallStarted, std::string> StartServiceCall(
      const wasm::StartServiceCallRequest& request);

  // StartConvarQuery asks a player's client for one of its console
  // variables, which a later frame answers with a ConvarAnswered event.
  std::expected<wasm::players::ConvarQueryStarted, std::string> StartConvarQuery(
      const wasm::players::StartConvarQueryRequest& request);

  // PostToWorker hands payload to the worker that runs script, a file of the
  // mod, starting that worker on its first request, and ends reply with its
  // answer.
  void PostToWorker(const std::string& script, std::string payload, WasmReply reply);

  // PlayerSetting returns the value of the setting named key for the player
  // in slot: the kept value while the manifest still accepts it, and the
  // default otherwise.
  std::expected<std::string, std::string> PlayerSetting(int32_t slot, std::string_view key);

  // SetPlayerSetting keeps the player's new value of the setting named key.
  std::expected<void, std::string> SetPlayerSetting(int32_t slot, std::string_view key,
                                                    std::string_view value);

  // SettingChanged delivers a setting a player changed outside the mod, when
  // the player is in the game and the manifest accepts the value.
  void SettingChanged(uint64_t steam_id, std::string_view key, std::string_view value);

  // AddMetric adds to the total of the metric named name for the player in
  // slot.
  std::expected<void, std::string> AddMetric(int32_t slot, std::string_view name, double value,
                                             std::string_view label);

  // Files returns the mod's files: those it wrote over those the running
  // build ships.
  ModFiles Files() const {
    return {.written = host_.files.empty() ? host_.files : host_.files / slug_, .data = data_};
  }

  // Impacted delivers a watched projectile's impact to the mod.
  void Impacted(const wasm::combat::ImpactEvent& event) {
    if (instance_) {
      static_cast<void>(mod_.Impact(event));
    }
  }

  uint32_t InterfaceVersion() const override { return PluginInterfaceVersion; }

  const char* Name() const override { return name_.c_str(); }

  // Slug names the mod's build, which keys its files, roles and interface.
  const std::string& Slug() const { return slug_; }

  // BoardVersion returns the version in the manifest attached to this instance.
  std::optional<uint32_t> BoardVersion(std::string_view name) const;

  bool Start() override;
  void Tick() override;
  void Stop() override;

  // FrameBudget returns the budget of this mod's frames in microseconds, or
  // zero when the flag leaves the mod out.
  uint32_t FrameBudget() const;

 private:
  // Begin starts the mod and learns which events it consumes, reporting
  // whether it started.
  std::expected<void, std::string> Begin(bool reloaded);
  // Halt stops the running instance: it ends the instance's hold, movement,
  // subscriptions, game state and interfaces, then releases the instance.
  void Halt();
  // ListenForRestart hears the players' restart command for the plugin's
  // lifetime, since a stopped instance has no commands of its own.
  void ListenForRestart();
  // Slowed reports a slow event and offers the players a restart, in case
  // the mod is stuck.
  void Slowed(std::string_view report);
  // Stopped leaves a failed instance stopped and offers the players its
  // restart until one asks for it.
  void Stopped();
  // Warn tells every player in the game what happened to the mod, after its
  // name.
  void Warn(std::string_view what);
  // Withdraw ends the restart offer, and a request for it.
  void Withdraw();
  // Restart starts the running build again in a new instance, in place of a
  // stopped or a running one.
  void Restart();
  // Succeed halts the running instance and starts instance, with build when
  // a reload brought one, once the bots the halted instance removed have left.
  std::expected<void, std::string> Succeed(std::unique_ptr<wasm::Instance> instance,
                                           std::optional<Build> build);
  // Arrive starts the instance that Succeed holds back, when its
  // predecessor's bots have left or kDepartWait passed.
  std::expected<void, std::string> Arrive();
  // World restarts movement and sends the mod its world event. Tick calls it
  // on the first frame after world_due_ is set.
  void World();
  // SteamId returns the account of the player in slot, or zero for a bot or
  // an empty slot.
  static uint64_t SteamId(int32_t slot);
  // Send is the transport of mod_: it delivers one event and stops a mod
  // whose instance failed.
  std::expected<wasm::Reply, std::string> Send(const wasm::Call& call);
  // ReportPlayers delivers PlayersChanged when the player slots changed
  // since the instance last heard of them.
  void ReportPlayers();
  void ListenToPlayers();
  void ListenToCombat();
  bool Hit(const gameinterop::DamageContactEvent& contact);
  // Contact returns what the mod does with a hit between the entities with
  // the handles attacker and victim.
  PlayerScope::Contact Contact(uint32_t attacker, uint32_t victim) const;
  // Fought queues an applied hit, a cast, a heal, a level, a swing, a parry
  // or a watched modifier event for a mod whose wants ask for it, and a
  // movement fact or completed interaction for the movement samples.
  void Fought(const gameinterop::CombatEvent& event, const wasm::StartResult& wants);
  void DeliverDamaged();
  // DeliverCombat tells the mod the casts, heals, levels, swings, parries and
  // watched modifier events queued since the last frame.
  void DeliverCombat();
  // DeliverTyped tells the mod one queued heal, level, swing or parry it
  // hears.
  void DeliverTyped(const gameinterop::CombatEvent& fact);
  // EntityOf reads a game handle as the wire's entity, zero for none.
  static uint32_t EntityOf(uint32_t handle);
  // SlotOf returns the slot of the player whose hero has this handle, or -1.
  int32_t SlotOf(uint32_t handle) const;
  // Serves reports whether the mod hears about the entity with this handle:
  // any entity for a mod that serves everyone, and only its players' heroes
  // for a limited one.
  bool Serves(uint32_t entity) const;
  // Sample fills a frame that starts a new tick with the watched heroes'
  // movement and the facts queued since the last one.
  void Sample(wasm::FrameEvent& frame);
  // ReportCalls sends the calls counted since the last report to the
  // observers, when there were any.
  void ReportCalls();
  // GameOpen reports whether the engine opened a game; a check opens none,
  // so its mod hears no game and reaches none.
  bool GameOpen() const;
  // WithoutGame reports whether the host runs mods with no game, on its own
  // clock and with a stand-in player.
  bool WithoutGame() const;

  // WorldOpen reports whether the mod lives in a world with players, a game's
  // or that of a host without one; a check has neither.
  bool WorldOpen() const { return GameOpen() || WithoutGame(); }

  // Play runs a frame's game work: the definitions, the game's own frame,
  // the movement model and the queued deliveries.
  void Play();
  // Observe fills a frame with the game clock and the heroes' movement.
  void Observe(wasm::FrameEvent& frame);
  // DeliverGameEvents passes on the button changes and ended restores the
  // game queued.
  void DeliverGameEvents();
  // DeliverServiceReplies tells the mod of each started service call that
  // ended.
  void DeliverServiceReplies();
  // DeliverConvarAnswers tells the mod of each console variable query that
  // ended.
  void DeliverConvarAnswers();
  // DropConvarQueries forgets the mod's waiting console variable queries.
  void DropConvarQueries();
  void Unsubscribe();
  // Move installs the manifest's movement model on the server.
  void Move();
  // Steer delivers last frame's landings and gives the movement model this
  // frame's heroes.
  void Steer();
  // Chat delivers one chat line to a mod that asked for chat.
  void Chat(const gameinterop::NativeChatHook::Message& line);
  // Ping offers one player's ping to a mod that asked for pings, reports
  // whether the mod blocks it, and adds the slots it mutes the voice line
  // for to voice_muted.
  bool Ping(const gameinterop::NativePingFilter::Ping& ping, uint64_t& voice_muted);
  void ShowUi(int32_t slot, const ui::Change& change);
  // Leave drops the player in slot from the mod, which hears them leave if
  // they joined. reason is the engine's disconnect reason when they leave
  // the server, and nullopt when they stay but the mod stops serving them.
  void Leave(int32_t slot, std::optional<int32_t> reason);
  // Away drops the interface of the player in slot, whose client disconnected
  // while the server holds their seat.
  void Away(int32_t slot);
  // DropUi forgets the interface of the player in slot and resets it.
  void DropUi(int32_t slot);
  // HandOn hands the player's metric totals to the host's metrics, or logs
  // them, and forgets them.
  void HandOn(int32_t slot);
  // Call answers one call from the mod and logs a failed one. On a host
  // without a game, a call that needs one is answered empty and logged once
  // per method, since a mod may make it every frame.
  wasm::Reply Call(const wasm::Call& call);
  void Failed(std::string_view error);

  // host_ outlives the plugin.
  Mods& host_;
  // name_ names this running instance and slug_ its build; they differ when
  // one build runs as several instances.
  std::string name_;
  std::string slug_;
  // engine_ outlives the plugin; the host owns it.
  EngineHost* engine_;
  // check_only_ is true when the host only checks the mod, which the mod
  // hears at its start.
  bool check_only_;
  // Admission policy is fixed for this plugin, including reloads.
  const bool enforce_required_services_;
  std::vector<std::string> args_;
  std::unique_ptr<wasm::Instance> instance_;
  // path_ is where the running build was read from.
  std::filesystem::path path_;
  // module_ is the running build's WebAssembly, which a restart instantiates
  // again; source_ is its interpreted entry, sent at each start.
  std::vector<uint8_t> module_;
  std::vector<uint8_t> source_;
  // manifest_ and collision_ are the running build's; tuned_ is true once the
  // manifest's definition changes are written in the current world, and
  // untuned_ keeps the game's own values they overwrote until the instance
  // halts.
  wasm::Manifest manifest_;
  std::vector<uint8_t> collision_;
  bool tuned_ = false;
  wasm::DefinitionUndo untuned_;
  // data_ is the running build's data/ directory.
  std::filesystem::path data_;
  // locales_ holds the running build's optional locales/*.json catalogs.
  LocaleCatalog locales_;
  // clock_error_ is the last reason the server clock could not be read, so
  // each new reason is logged once.
  std::string clock_error_;
  // held_ is true while the running instance keeps itself through reloads,
  // and waiting_ holds the newest build a reload brought meanwhile.
  bool held_ = false;
  std::optional<Build> waiting_;

  // Successor is an instance that waits until a deadline for the bots its
  // predecessor removed to leave, so it starts without seeing them as
  // players.
  struct Successor {
    std::unique_ptr<wasm::Instance> instance;
    std::optional<Build> build;
    std::chrono::steady_clock::time_point until;
  };

  std::optional<Successor> successor_;

  // SlowOffer is the restart a slow event offers until a deadline.
  struct SlowOffer {
    std::chrono::steady_clock::time_point until;
  };

  // StoppedOffer is the restart a failed instance offers until a player
  // asks for it.
  struct StoppedOffer {};

  // RestartAsked is a player's or the host's request, which the next frame
  // carries out.
  struct RestartAsked {};

  // RestartHeld is the host's request made while the running instance held
  // itself, which the first frame after the hold's release carries out.
  struct RestartHeld {};

  // Offer is where a restart stands: none offered, a slow event's or a
  // stopped instance's offer, or one already asked for, due now or after the
  // hold.
  using Offer = std::variant<std::monostate, SlowOffer, StoppedOffer, RestartAsked, RestartHeld>;

  // offer_ is the current restart offer, and warned_at_ the players' last
  // warning. restart_command_ hears the request once it is active.
  Offer offer_;
  std::chrono::steady_clock::time_point warned_at_;
  Subscription restart_command_;
  // movement_ steps every hero while a world is loaded. hero_slots_ maps
  // this frame's heroes to their slots, and floor_known_ is true once the
  // world entity under the heroes is.
  std::optional<quake::PlayerMovement> movement_;
  std::map<uint32_t, int32_t> hero_slots_;
  bool floor_known_ = false;
  // mod_ delivers events to the running instance. sending_ is true while
  // one is delivered, and reported_ is the connection and roles revisions
  // the running instance last heard, or nullopt before it heard them.
  wasm::ModClient mod_;
  bool sending_ = false;
  std::optional<std::tuple<uint64_t, uint64_t, uint64_t>> reported_;
  // attendance_ is the players the running instance heard join, and
  // deferred_leaves_ the leaves that came during one of its events, which
  // the next report delivers.
  Attendance attendance_;
  std::vector<wasm::players::PlayerLeftEvent> deferred_leaves_;
  // wants_ is the running instance's start answer: the events it consumes.
  wasm::StartResult wants_;
  // scope_ is the players the mod serves, across instances.
  PlayerScope scope_;
  // game_ answers the running instance's calls and holds what it placed in
  // the game.
  PluginGame game_;
  // world_ follows world loads and endings for the plugin's lifetime; map_
  // names the loaded world, so a reload starts in it at once, and world_due_
  // is true while the running instance waits for the next frame to hear of
  // it.
  Subscription world_;
  std::optional<std::string> map_;
  bool world_due_ = false;
  // players_ holds the instance's player callbacks.
  Subscription players_;
  // combat_ holds the instance's damage subscription, which starts with a
  // loaded world. adjusted_ carries the
  // amount the mod chose for the hit being decided, from suppression to
  // adjustment, which the engine runs back to back.
  Subscription combat_;
  // combat_unavailable_ is true once the combat hook failed to install in this
  // world; the next world and a new scope try again.
  bool combat_unavailable_ = false;
  std::optional<float> adjusted_;
  // damaged_ queues applied hits and facts_ movement facts, which the engine
  // may report off the engine thread, until a frame delivers them.
  std::mutex damaged_lock_;
  std::vector<gameinterop::DamageTakenEvent> damaged_;
  std::vector<wasm::HeroMovement::MovementFact> facts_;
  // casts_ and fired_ queue the casts and watched modifier events the same
  // way. watched_ holds, by the running game's value for each watched event,
  // the names the mod gave it, and changes only under the lock.
  std::vector<gameinterop::AbilityExecutedEvent> casts_;
  std::vector<gameinterop::ModifierFiredEvent> fired_;
  // typed_ queues heals, levels, swings and parries the same way, in the
  // order the game fired them.
  std::vector<gameinterop::CombatEvent> typed_;
  std::unordered_map<uint32_t, std::vector<std::string>> watched_;
  // sampled_ is the last tick the movement samples went out on.
  std::optional<uint64_t> sampled_;
  // ui_ follows the interface the running instance shows each player.
  wasm::UiTrees ui_;
  // tallies_ holds each player's metric totals by slot, with the account
  // they belong to, until the player leaves or the mod stops.
  std::map<int32_t, std::pair<uint64_t, wasm::Tally>> tallies_;
  // handoff_ is the game's handoff state, and handoff_players_ each player's
  // by slot, with the account it belongs to. Both outlive instances until
  // the mod stops; a player's ends when they leave.
  std::string handoff_;
  std::map<int32_t, std::pair<uint64_t, std::string>> handoff_players_;
  // pacer_ decides which of the mod's frames run. paced_ counts the frames
  // due since shed_logged_, the last log of the skipped ones, and skipped_
  // those of them that pacer_ skipped; slowest_ is the slowest frame since
  // then, slowest_report_ describes where that frame's processor time went,
  // and slowest_frame_ holds the same with the stacks sampled during it.
  wasm::FramePacer pacer_;
  std::chrono::steady_clock::time_point shed_logged_;
  uint32_t paced_ = 0;
  uint32_t skipped_ = 0;
  std::chrono::steady_clock::duration slowest_{};
  std::string slowest_report_;
  wasm::profile::SlowFrame slowest_frame_;

  // service_calls_ holds the running instance's started service calls until
  // a frame delivers their ends.
  wasm::ServiceCalls service_calls_;

  // convar_queries_ holds the running instance's console variable queries
  // until a frame delivers their answers.
  wasm::ModConvarQueries convar_queries_;

  // workers_ holds the instance's compute workers by the file of their
  // script, started by the first call that names it.
  std::map<std::string, std::unique_ptr<wasm::Worker>> workers_;

  // absent_calls_ holds the methods the running instance called that need the
  // game its host does not run, each logged when it was added.
  std::set<std::string, std::less<>> absent_calls_;

  // calls_ counts the mod's host calls since calls_reported_, the last time
  // they went to the observers.
  wasm::CallProfile calls_;
  std::chrono::steady_clock::time_point calls_reported_;

  // Section is one part of the host's own frame work, timed since
  // calls_reported_: Play runs on every open frame, Observe on each frame
  // the mod receives. ReportCalls logs both and starts them afresh.
  struct Section {
    uint32_t frames = 0;
    std::chrono::steady_clock::duration total{};
    std::chrono::steady_clock::duration slowest{};
    void Add(std::chrono::steady_clock::duration spent);
  };

  Section play_;
  Section observe_;
};

}  // namespace modlock::wasm
