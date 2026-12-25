#pragma once

#include <chrono>
#include <cstdint>
#include <memory>
#include <optional>
#include <set>
#include <span>
#include <string>
#include <string_view>
#include <vector>

#include "modlock/engine_host.h"
#include "modlock/plugin.h"
#include "modlock/wasm_host.h"
#include "try.h"
#include "wasm/combat/combat_feed.h"
#include "wasm/combat/tuning.h"
#include "wasm/host_service.gen.h"
#include "wasm/players/player_feed.h"
#include "wasm/players/player_records.h"
#include "wasm/players/quake_model.h"
#include "wasm/runtime/build.h"
#include "wasm/runtime/game.h"
#include "wasm/runtime/instance.h"
#include "wasm/runtime/mod_meter.h"
#include "wasm/runtime/mods.h"
#include "wasm/runtime/restart_offer.h"
#include "wasm/runtime/service_desk.h"
#include "wasm/runtime/stand_in_calls.h"
#include "wasm/ui/ui_session.h"

namespace modlock::wasm {

// WasmPlugin connects one sandboxed mod to the engine. Frames arrive through
// Tick. Player commands arrive as chat lines that start with a slash and as
// console commands the server receives; the game client rejects console
// commands it does not know, so chat is how players reach a mod. All of them
// run on the engine thread, as do the mod's host calls. A reload swaps the
// instance in place and starts it again; what the old instance placed in the
// game goes with it. While the running instance holds itself, a reload waits
// for its release.
//
// The plugin owns the instance's lifecycle. Each of its parts owns one thing
// the mod hears or keeps, and releases it when the instance halts.
class WasmPlugin final : public Plugin, private PluginCalls, private GameOwner {
 public:
  // name names this running instance and slug its build.
  WasmPlugin(Mods& host, std::string name, std::string slug, const PluginContext& context);
  ~WasmPlugin() override;

  // Instantiate loads module, answering its host calls through this plugin.
  Result<std::unique_ptr<Instance>> Instantiate(std::span<const uint8_t> module);

  // Attach takes the first loaded instance and the build it runs.
  void Attach(std::unique_ptr<Instance> instance, Build build);

  // Reload replaces the running instance with build and starts it once the
  // old instance's bots have left, or keeps build for the first frame after
  // a held instance releases its hold.
  Result<> Reload(Build build);

  // Held reports whether the running instance keeps itself through reloads.
  bool Held() const { return held_; }

  // Busy reports whether this mod's code or host work for it is on the stack.
  bool Busy() const { return working_ > 0; }

  // Restarts is where the mod's restart stands.
  const RestartOffer& Restarts() const { return restart_; }

  // RequestRestart restarts the mod in a new instance on the next frame, or
  // after its hold unless force is set (RestartOffer::Request).
  void RequestRestart(bool force) { restart_.Request(force, held_); }

  // Scope limits the mod to scope. Each player it stops serving leaves it as
  // a disconnected player does, and the mod hears its new player list before
  // its next event.
  void Scope(WasmScope scope);

  // Scoped is the part of the server the mod serves.
  const PlayerScope& Scoped() const { return mod_.scope; }

  // AssignTeams gives this instance the host's initial team assignments.
  Result<> AssignTeams(const TeamAssignments& request) {
    return game_.seating.AssignTeams(request);
  }

  // SettingChanged delivers a setting a player changed outside the mod.
  void SettingChanged(uint64_t steam_id, std::string_view key, std::string_view value) {
    records_.SettingChanged(steam_id, key, value);
  }

  // LanguageChanged redraws the player's interface in language and tells the
  // running instance.
  void LanguageChanged(int32_t slot, std::string_view language);

  // Serve delivers one call to a service the mod serves and returns its answer.
  Result<std::string> Serve(const ServiceCall& call);

  // Command offers the mod a console command the player in slot sent, a
  // press of one of its buttons included, and reports whether the mod took
  // it. The game's own commands reach it through the engine; the host's
  // controller sends others in the player's name.
  bool Command(int32_t slot, std::string_view line);

  // HearRestart offers a console command line to this mod's restart offer.
  bool HearRestart(std::string_view line) { return restart_.HearCommand(line); }

  // BoardVersion returns the version in the manifest attached to this instance.
  std::optional<uint32_t> BoardVersion(std::string_view name) const;

  // WantsFrames reports whether a running instance takes frame events.
  bool WantsFrames() const { return mod_.wants.frames() && mod_.instance; }

  uint32_t InterfaceVersion() const override { return PluginInterfaceVersion; }

  const char* Name() const override { return mod_.name.c_str(); }

  bool Start() override;
  void Tick() override;
  void Stop() override;

 private:
  // Working marks the plugin busy while on the stack.
  struct Working {
    WasmPlugin& plugin;
    explicit Working(WasmPlugin& p) : plugin(p) { ++plugin.working_; }
    ~Working() { --plugin.working_; }
    Working(const Working&) = delete;
    Working& operator=(const Working&) = delete;
  };

  // Successor is an instance that waits until a deadline for the bots its
  // predecessor removed to leave, so it starts without seeing them as
  // players.
  struct Successor {
    std::unique_ptr<Instance> instance;
    std::optional<Build> build;
    std::chrono::steady_clock::time_point until;
  };

  // The calls of the mod that reach beyond its game.
  Result<> Log(const LogRequest& request) override;
  Result<> Ui(const ui::UiRequest& request) override;
  Result<ServiceReply> CallService(const ServiceCall& request) override;
  Result<ServiceCallStarted> StartServiceCall(const StartServiceCallRequest& request) override;
  Result<players::ConvarQueryStarted> StartConvarQuery(
      const players::StartConvarQueryRequest& request) override;
  Result<settings::SettingResponse> PlayerSetting(
      const settings::PlayerSettingRequest& request) override;
  Result<> SetPlayerSetting(const settings::SetPlayerSettingRequest& request) override;
  Result<> AddMetric(const metrics::AddMetricRequest& request) override;
  Result<> HoldReload(const abilities::HoldReloadRequest& request) override;
  Result<> Handoff(const HandoffRequest& request) override;
  Result<HandedOffResponse> HandedOff() override;
  Result<> PlayerHandoff(const HandoffPlayerRequest& request) override;
  Result<HandedOffResponse> PlayerHandedOff(const players::PlayerRequest& request) override;
  Result<ReadFileResponse> ReadFile(const ReadFileRequest& request) override;
  Result<ReadFileBytesResponse> ReadFileBytes(const ReadFileRequest& request) override;
  Result<> WriteFile(const WriteFileRequest& request) override;
  Result<LocalizeResponse> Localize(const LocalizeRequest& request) override;

  // What the game asks of the plugin.
  bool Serves(int32_t slot) const override { return mod_.scope.Serves(slot); }

  void Describe(players::PlayersResponse& players) override;
  void Impacted(const combat::ImpactEvent& event) override;

  // Call answers one call from the mod and logs a failed one.
  Reply Call(const wasm::Call& call);

  // Send is the transport of the mod's events: it delivers one and stops a
  // mod whose instance failed.
  Result<Reply> Send(const wasm::Call& call);

  // Begin starts the mod and learns which events it consumes, reporting
  // whether it started.
  Result<> Begin(bool reloaded);
  // Halt stops the running instance: it ends the instance's hold, movement,
  // subscriptions, game state and interfaces, then releases the instance.
  void Halt();
  // Hold keeps the running instance through reloads while held is true.
  void Hold(bool held);
  // Failed reports that the mod stopped or did not start.
  void Failed(std::string_view error);
  // Restart starts the running build again in a new instance, in place of a
  // stopped or a running one.
  void Restart();
  // Succeed halts the running instance and starts instance, with build when
  // a reload brought one, once the bots the halted instance removed have left.
  Result<> Succeed(std::unique_ptr<Instance> instance, std::optional<Build> build);
  // Arrive starts the instance that Succeed holds back, when its
  // predecessor's bots have left or a deadline passed.
  Result<> Arrive();

  // WorldReady starts everything that waits for a world, as map has loaded.
  void WorldReady(std::string_view map);
  // World sends the mod its world event, on the world's first frame.
  void World();
  // ListenToPlayers hears the players' chat, commands, team choices, pings
  // and departures while the instance runs.
  void ListenToPlayers();
  // Keep adds made to into, or logs that its feature is unavailable. Each
  // subscription stands alone: a hook that cannot install disables its feature
  // and leaves the others running.
  void Keep(Subscription& into, Result<Subscription> made, std::string_view feature);
  // Chat offers one chat line to a mod that asked for chat, and then as a
  // command when it starts as one.
  void Chat(const gameinterop::NativeChatHook::Message& line);
  // Ping offers one player's ping to the mod, reports whether the mod blocks
  // it, and adds the slots it mutes the voice line for to voice_muted.
  bool Ping(const gameinterop::NativePingFilter::Ping& ping, uint64_t& voice_muted);
  // Leave drops the player in slot from the mod, which hears them leave if
  // they joined. reason is the engine's disconnect reason when they leave
  // the server, and nullopt when they stay but the mod stops serving them.
  void Leave(int32_t slot, std::optional<int32_t> reason);

  // Play runs a frame's game work: the definitions, the game's own frame,
  // the movement model and the queued deliveries.
  void Play();
  // DeliverGameEvents passes on the button changes, launches and ended
  // restores the game queued.
  void DeliverGameEvents();
  // Frame delivers the frame that began at began to the mod.
  void Frame(std::chrono::steady_clock::time_point began);
  // Observe fills a frame with the game clock and the heroes' movement.
  void Observe(FrameEvent& frame);
  // FrameBudget returns the budget of this mod's frames in microseconds, or
  // zero when the flag leaves the mod out.
  uint32_t FrameBudget() const;

  // check_only_ is true when the host only checks the mod, which the mod
  // hears at its start.
  const bool check_only_;
  // Admission policy is fixed for this plugin, including reloads.
  const bool enforce_required_services_;
  std::vector<std::string> args_;

  LoadedMod mod_;
  // game_ answers the running instance's calls and holds what it placed in
  // the game.
  Game game_;
  StandInCalls stand_in_;
  Tuning tuning_;
  QuakeModel quake_;
  CombatFeed combat_;
  PlayerFeed roster_;
  PlayerRecords records_;
  UiSession ui_;
  ServiceDesk services_;
  RestartOffer restart_;
  ModMeter meter_;

  // held_ is true while the running instance keeps itself through reloads,
  // and waiting_ holds the newest build a reload brought meanwhile.
  bool held_ = false;
  std::optional<Build> waiting_;
  std::optional<Successor> successor_;
  // sending_ is true while an event is delivered.
  bool sending_ = false;
  bool halting_ = false;
  int working_ = 0;
  // clock_error_ is the last reason the server clock could not be read, so
  // each new reason is logged once.
  std::string clock_error_;
  // absent_calls_ records each method logged as unavailable without a game.
  std::set<std::string> absent_calls_;
  // map_ names the loaded world, so a reload starts in it at once, and
  // world_due_ is true while the running instance waits for the next frame to
  // hear of it.
  std::optional<std::string> map_;
  bool world_due_ = false;
  // world_ follows world loads and endings for the plugin's lifetime, and
  // players_ holds the instance's player callbacks.
  Subscription world_;
  Subscription players_;
};

}  // namespace modlock::wasm
