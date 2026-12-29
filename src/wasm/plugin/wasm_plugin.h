#pragma once

#include <chrono>
#include <cstdint>
#include <expected>
#include <filesystem>
#include <map>
#include <memory>
#include <optional>
#include <set>
#include <span>
#include <string>
#include <string_view>
#include <tuple>
#include <utility>
#include <vector>

#include "modlock/engine_host.h"
#include "modlock/plugin.h"
#include "modlock/wasm_host.h"
#include "quake/player_movement.h"
#include "wasm/combat/combat_queue.h"
#include "wasm/core/files.h"
#include "wasm/core/mod_log.h"
#include "wasm/definitions/definition_tuning.h"
#include "wasm/game/game.h"
#include "wasm/metrics/metrics.h"
#include "wasm/players/attendance.h"
#include "wasm/players/player_scope.h"
#include "wasm/plugin/build.h"
#include "wasm/plugin/convar_queries.h"
#include "wasm/plugin/frame_pacer.h"
#include "wasm/plugin/handoff_state.h"
#include "wasm/plugin/mods.h"
#include "wasm/plugin/plugin_game.h"
#include "wasm/plugin/restart_offer.h"
#include "wasm/plugin/service_calls.h"
#include "wasm/plugin/skipped_frames.h"
#include "wasm/plugin/worker.h"
#include "wasm/profile/call_profile.h"
#include "wasm/runtime/instance.h"
#include "wasm/ui/locales.h"
#include "wasm/ui/ui.h"

namespace modlock::wasm {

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
        log_(host.Log(slug_)),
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

  // Instantiate loads build's module, answering its host calls through this
  // plugin. A compiled mod's top-level code runs here, before the mod starts and,
  // in a reload, while the old build still runs, so the plugin answers from what
  // build ships until the load ends.
  std::expected<std::unique_ptr<wasm::Instance>, std::string> Instantiate(const Build& build);

  // WithAddon returns text with each {addon} as the mod's host calls read it
  // now.
  std::string WithAddon(std::string text) const { return game_.WithAddon(std::move(text)); }

  // Attach takes the first loaded instance and the build it runs.
  void Attach(std::unique_ptr<wasm::Instance> instance, Build build) {
    // Take the instance and the build it runs.
    instance_ = std::move(instance);
    path_ = std::move(build.path);
    module_ = std::move(build.module);
    source_ = std::move(build.source);
    static_cast<void>(Ship(ShippedBy(build)));
    collision_ = std::move(build.collision);
    game_.UseStepModule(std::move(build.step));
    ui_.SetLocales(&shipped_.locales);
    tuning_.Renew();
    offer_.Withdraw();
  }

  // Locales returns this mod's immutable localization catalog.
  const LocaleCatalog& Locales() const { return shipped_.locales; }

  // OnPlayerLanguageChanged re-projects slot's active HUD for language and
  // notifies the running instance.
  void OnPlayerLanguageChanged(int32_t slot, std::string_view language);

  // Reload replaces the running instance with build and starts it once the
  // old instance's bots have left. It keeps build for the next frame when the
  // running instance is handling an event, and for the first frame after the
  // release when it holds itself.
  std::expected<void, std::string> Reload(Build build);

  // Hold keeps the running instance through reloads while held is true.
  void Hold(bool held);

  // Held reports whether the running instance keeps itself through reloads.
  bool Held() const { return held_; }

  // Busy reports whether the mod's code, or work the plugin does for it, is
  // running further up the stack, so that Stop or the destructor would free
  // what that code returns to.
  bool Busy() const { return working_ > 0; }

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
  bool Restarting() const { return offer_.Asked(); }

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

  // Log writes one line to the server log under the mod's name and tells the
  // observers, unless the mod has spent what it may log.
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
    return {.written = host_.files.empty() ? host_.files : host_.files / slug_,
            .data = shipped_.data};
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
  // Shipped is what a build ships that a mod's host calls read: its manifest, its
  // data/ directory and its optional locales/*.json catalogs.
  struct Shipped {
    wasm::Manifest manifest;
    std::filesystem::path data;
    LocaleCatalog locales;
  };

  // ShippedBy returns what build ships, without texts when its catalogs do not
  // read.
  static Shipped ShippedBy(const Build& build);

  // Ship answers the mod's host calls from shipped, and returns what it replaces.
  Shipped Ship(Shipped shipped);

  // InstantiateModule loads module, whose top-level code reads what is shipped
  // now.
  std::expected<std::unique_ptr<wasm::Instance>, std::string> InstantiateModule(
      std::span<const uint8_t> module);

  // Working marks the plugin busy while it is in scope.
  class Working {
   public:
    explicit Working(WasmPlugin& plugin) : plugin_(plugin) { ++plugin_.working_; }

    ~Working() { --plugin_.working_; }

    Working(const Working&) = delete;
    Working& operator=(const Working&) = delete;

   private:
    WasmPlugin& plugin_;
  };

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
  // WarnStopped tells the players that the mod stopped and how to start it.
  void WarnStopped();
  // FollowOffer restarts the mod when asked and no hold delays it, or reminds
  // the players that a stopped mod stopped.
  void FollowOffer();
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
  // ReplaceInstance starts the build that waited for a hold's release, and the
  // successor of a halted instance.
  void ReplaceInstance();
  // DeliverFrame sends the mod a frame that its pace lets run, and reports the
  // frames that slow ones cost.
  void DeliverFrame();
  // OnWorld records that map loaded and starts everything that waits for a
  // world.
  void OnWorld(std::string_view map);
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
  // Listen adds a subscription to subscriptions, or logs what the mod loses
  // without it.
  void Listen(Subscription& subscriptions, std::expected<Subscription, std::string> made,
              std::string_view lost);
  // ChatCommand returns the command in a chat line, which starts with a slash,
  // or with ".", "+" or "-" for players whose chat keeps a slash line to
  // itself.
  static std::optional<std::string_view> ChatCommand(std::string_view text);
  void ListenToPlayers();
  void ListenToCombat();
  // WantsCombat reports whether the mod hears or rules fights: it wants one of
  // their events, moves players or serves some.
  bool WantsCombat() const;
  // WatchModifierEvents watches the modifier events the mod named. A name the
  // game lacks disables only that event.
  void WatchModifierEvents();
  bool Hit(const gameinterop::DamageContactEvent& contact);
  // Contact returns what the mod does with a hit between the entities with
  // the handles attacker and victim.
  PlayerScope::Contact Contact(uint32_t attacker, uint32_t victim) const;
  void DeliverDamaged();
  // DeliverCombat tells the mod the casts, heals, levels, swings, parries and
  // watched modifier events queued since the last frame.
  void DeliverCombat();
  // Deliver tells the mod one queued event if it serves an entity the event
  // names. A watched event goes out under each of the names the mod gave it.
  void Deliver(const gameinterop::HealedEvent& heal);
  void Deliver(const gameinterop::LevelChangedEvent& level);
  void Deliver(const gameinterop::MeleeEvent& melee);
  void Deliver(const gameinterop::ParryEvent& parry);
  void Deliver(const gameinterop::ModifierFiredEvent& fired, const std::vector<std::string>& names);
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
  // Report hands the running mod, through send, the event that read makes of
  // what a player's game reported.
  template <typename Read, typename Event>
  std::expected<void, std::string> Report(
      Read read, std::expected<void, std::string> (wasm::ModClient::*send)(const Event&));
  // SpeakLanguage records the language that a player's game reports.
  void SpeakLanguage(int32_t slot, const std::string& language);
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
  // log_ is the log every instance of the mod's build shares.
  std::shared_ptr<ModLog> log_;
  // working_ counts the Working marks in scope.
  int working_ = 0;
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
  // shipped_ and collision_ are the running build's, except that shipped_ is a
  // new build's while its module loads. tuning_ keeps the manifest's definition
  // changes in the game until the instance halts.
  Shipped shipped_;
  std::vector<uint8_t> collision_;
  DefinitionTuning tuning_;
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

  // offer_ is where a restart of the mod stands. restart_command_ hears the
  // players ask for it.
  RestartOffer offer_;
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
  // halting_ is true while Halt releases the running instance.
  bool halting_ = false;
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
  // combat_ holds the instance's combat subscription, which starts with a
  // loaded world. adjusted_ carries the amount the mod chose for the hit being
  // decided, from suppression to adjustment, which the engine runs back to
  // back.
  Subscription combat_;
  // combat_unavailable_ is true once the combat hook failed to install in this
  // world; the next world and a new scope try again.
  bool combat_unavailable_ = false;
  std::optional<float> adjusted_;
  // fought_ queues what the mod hears of the game's fights until a frame
  // delivers it.
  CombatQueue fought_;
  // sampled_ is the last tick the movement samples went out on.
  std::optional<uint64_t> sampled_;
  // ui_ follows the interface the running instance shows each player.
  wasm::UiTrees ui_;
  // tallies_ holds each player's metric totals by slot, with the account
  // they belong to, until the player leaves or the mod stops.
  std::map<int32_t, std::pair<uint64_t, wasm::Tally>> tallies_;
  // handoff_ is what the running build hands the next one. It outlives
  // instances until the mod stops; a player's part ends when they leave.
  HandoffState handoff_;
  // pacer_ decides which of the mod's frames run, and skipped_ reports the
  // ones that do not.
  wasm::FramePacer pacer_;
  SkippedFrames skipped_;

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
