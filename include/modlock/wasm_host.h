#pragma once

#include <cstdint>
#include <expected>
#include <filesystem>
#include <functional>
#include <memory>
#include <optional>
#include <set>
#include <string>
#include <string_view>

#include "google/protobuf/repeated_ptr_field.h"
#include "modlock/export.h"
#include "modlock/plugin.h"
#include "modlock/plugin_library.h"
#include "modlock/wasm_metrics.h"
#include "modlock/wasm_settings.h"
#include "src/wasm/controllers/controllers.pb.h"
#include "src/wasm/match.pb.h"
#include "src/wasm/players/players.pb.h"
#include "src/wasm/profile/profile.pb.h"
#include "src/wasm/ui/ui.pb.h"

namespace modlock {

// WasmScope is the part of a server a mod runs a game for, as when several
// mods run games for different players on one server.
struct WasmScope {
  // players are the slots the mod serves, or every player when nullopt.
  std::optional<std::set<int32_t>> players;
  // world lets a mod that serves some players still change the game for
  // every player, as the one game that owns the server's settings does. At
  // most one such mod runs at a time. A mod that serves every player always
  // may.
  bool world = false;
  // apart hides the heroes of the mod's players from every other player, and
  // every other player's hero from them.
  bool apart = false;
};

// WasmMessage is a message a mod shows one player. It borrows its text for the
// call it is passed to.
struct WasmMessage {
  // Kind is where the message shows: a line in chat, the center of the screen,
  // or an announcement under its title.
  enum class Kind { kChat, kCenter, kAnnouncement };

  int32_t slot = 0;
  Kind kind = Kind::kChat;
  // title heads an announcement.
  std::string_view title;
  // text is the message; empty center text clears it.
  std::string_view text;
};

// WasmHostObserver learns what happens to a WasmHost's mods. Its methods run
// on the engine thread, or on the thread that loads the mods before the engine
// starts.
class MODLOCK_API WasmHostObserver {
 public:
  virtual ~WasmHostObserver() = default;

  // Started reports a mod that started from the build read at path, the
  // directory or .wasm file given to Load or Reload; reloaded is true when it
  // started again, for a new build or after it stopped. A held mod starts the
  // newest build a reload brought, which path names.
  virtual void Started(std::string_view mod, const std::filesystem::path& path, bool reloaded) = 0;

  // Logged carries one line the mod logged, cut to 16 KiB. A mod that logs
  // more than the server's log keeps has lines left out here too.
  virtual void Logged(std::string_view mod, std::string_view text) = 0;

  // Failed reports a mod that stopped, or whose restart failed. A reload that
  // does not load is reported by Reload's result instead.
  virtual void Failed(std::string_view mod, std::string_view error) = 0;

  // Ui carries a change to the interface mod shows the player in slot. A mod
  // that stops, and a player who leaves, end with a reset change.
  virtual void Ui(std::string_view mod, int32_t slot, const wasm::ui::Change& change) = 0;

  // Messaged reports a message mod showed a player on a host without a game,
  // where no game shows it.
  virtual void Messaged(std::string_view /*mod*/, const WasmMessage& /*message*/) {}

  // Halted reports that mod's running build stopped: for a reload, a
  // restart, a failure or the mod's end. Its started service calls are
  // dropped before its next build starts, so a host forgets what it keeps
  // for them here, and their replies do nothing.
  virtual void Halted(std::string_view /*mod*/) {}

  // Slowed reports an event of mod that ran past its slow time and finished,
  // with where the time went. The players may restart a mod that stays stuck.
  virtual void Slowed(std::string_view /*mod*/, std::string_view /*report*/) {}

  // SlowFrame reports the slowest frame mod ran since its last report, with
  // the functions it spent the time in, about once a minute while the mod
  // skips frames to repay slow ones. The report holds no stacks when the mod
  // runs on a host that cannot sample, or the frame ended before the first
  // sample.
  virtual void SlowFrame(std::string_view /*mod*/, const wasm::profile::SlowFrame& /*report*/) {}

  // Held reports that mod took or released the hold that keeps its running
  // build through reloads. The mod may still be calling the host, so an
  // observer that replaces the mod does so after the call returns.
  virtual void Held(std::string_view /*mod*/, bool /*held*/) {}

  // Called reports the host calls mod made since its last report, about once
  // a minute while it calls and when its build stops, so a reload's calls
  // belong to the build that made them.
  virtual void Called(std::string_view /*mod*/, const wasm::profile::CallProfile& /*calls*/) {}

  // Commanded carries a line that mod sent to the server console, just before
  // the line runs, so a host that runs one mod after another can read what the
  // line is about to change and put it back once the mod ends.
  // SplitConsoleLine finds the variables a line names. The engine runs the
  // line after the call that sent it, so its change is not visible before then.
  //
  // Only a line that runs is reported: not one a mod may not run, nor one sent
  // on a host without a game. A line sent before the server's first world is
  // reported when that world starts and the line runs, even when mod has
  // stopped by then. A line mod sends while it stops, as when an observer calls
  // it from Halted, runs and is reported as any other. Once mod has stopped it
  // sends no more.
  virtual void Commanded(std::string_view /*mod*/, std::string_view /*line*/) {}

  // ControllersWanted notifies the controller whenever the set of players with
  // watched controllers changes, so it can relay subscriptions to those
  // clients.
  virtual void ControllersWanted(const wasm::controllers::ControllerWants& /*wants*/) {}
};

// WasmExtension answers mods' calls to one service the host provides. It
// receives the calling mod's name, the method and the payload, and returns
// the answer or an error the mod receives.
using WasmExtension = std::function<std::expected<std::string, std::string>(
    std::string_view mod, std::string_view method, std::string_view payload)>;

// WasmReply ends one started call to a service the host provides: with the
// answer, or an error the mod receives as the service's refusal. It may run
// on any thread, at most once; once the call timed out or the mod stopped,
// it does nothing.
using WasmReply = std::function<void(std::expected<std::string, std::string> answer)>;

// WasmLateExtension takes mods' started calls to one service the host
// provides, answered in a later frame. It receives the calling mod's name,
// the method, the payload and the reply that ends the call, which it may
// keep and run later. Modlock times the call out after at most 30 seconds.
using WasmLateExtension = std::function<void(std::string_view mod, std::string_view method,
                                             std::string_view payload, WasmReply reply)>;

// WasmHost runs WebAssembly mods. Each mod runs in its own sandbox and reaches
// the game only through the host requests in src/wasm/wasm.proto. An
// event that runs past half a second finishes; the host warns the players in
// chat and, for five minutes, lets any of them restart the mod with
// /restartmod. A trap, a runaway event past five seconds or an exhausted
// memory budget stops that mod with a log line; the server keeps running. A
// stopped mod clears what it placed and showed and stays stopped, with a
// warning in chat each minute, until a player restarts it with /restartmod,
// the host restarts it with Restart or a reload replaces it. Mods share one
// Wasmtime engine, and identical module bytes compile once while a mod uses
// them, so the mods of one interpreted language share one compiled
// interpreter.
//
// The host must outlive every plugin it loads. Its methods run on the engine
// thread, or before the engine starts.
class MODLOCK_API WasmHost {
 public:
  // interpreters is the directory with the interpreter modules that run
  // interpreted mods, such as quickjs.wasm for JavaScript.
  explicit WasmHost(std::filesystem::path interpreters);
  ~WasmHost();
  WasmHost(const WasmHost&) = delete;
  WasmHost& operator=(const WasmHost&) = delete;

  // Observe reports what happens to the mods to observer as well as to the
  // host's other observers. observer must stay valid until Unobserve.
  void Observe(WasmHostObserver* observer);

  // Unobserve stops reporting to observer.
  void Unobserve(WasmHostObserver* observer);

  // Load reads a built mod, either a directory with mod.json or a .wasm file,
  // runs its initialization, and returns a plugin that delivers server frames
  // and player commands to it. A directory's mod is named by its manifest's
  // slug, a file's by its stem. A non-empty name names this running instance
  // instead, so one build can run as several instances, such as one game for
  // two pairs of players: the host's calls, scopes and observers address the
  // instance by that name, while its files, roles and interface presses stay
  // its build's. Reload replaces only the instance named by its build.
  [[nodiscard]] std::expected<std::unique_ptr<Plugin>, std::string> Load(
      const std::filesystem::path& path, const PluginContext& context, std::string_view name = {});

  // Reload replaces the running mod of the same name with the build at path.
  // The mod keeps its place among the plugins: its old build stops and the
  // new one starts. A build that does not load leaves the old one running.
  // A mod that holds its running build keeps it, and the newest build
  // replaces it on the first frame after the mod releases the hold. A mod
  // that is handling an event finishes it, and the build replaces it on the
  // next frame.
  [[nodiscard]] std::expected<void, std::string> Reload(const std::filesystem::path& path);

  // Prepare compiles the module of the build at path on a background thread,
  // so that a later Load or Reload of it does not compile on the calling
  // thread; compiling a large module takes seconds, which the engine thread
  // cannot spare. It returns false while the module compiles and true once it
  // is ready, and an error when the build cannot be read or compiled; the
  // error is returned once, and the next call tries again. The host keeps the
  // newest prepared module of each mod until it is destroyed. Builds compile
  // one at a time, in the order they were first prepared.
  [[nodiscard]] std::expected<bool, std::string> Prepare(const std::filesystem::path& path);

  // Held reports whether the running mod named mod holds its build through
  // reloads and restarts.
  [[nodiscard]] bool Held(std::string_view mod) const;

  // Busy reports whether the code of the running mod named mod, or work the
  // host does for it, is running further up the stack. One mod's call can
  // reach another: removing a bot tells every mod that the bot left, and a
  // mod that hears it may ask the host to end the mod that removed it. Do not
  // stop or destroy a busy mod's plugin, which would free what the running
  // code returns to. End it once Busy is false, such as on the next frame.
  [[nodiscard]] bool Busy(std::string_view mod) const;

  // Restart starts the running mod named mod again on its next frame, in a
  // new instance of its running build: every value its code kept is gone,
  // and it hears the loaded world and the players as a fresh start does. Its
  // handoff state, scope and players' settings carry over, as through a
  // reload. A stopped mod starts again. A mod that holds its build restarts
  // on the first frame after it releases the hold, unless force is true; a
  // build that waits for the same hold starts in its place. A request while
  // one is pending is the same request, and force stops it waiting.
  [[nodiscard]] std::expected<void, std::string> Restart(std::string_view mod, bool force = false);

  // Restarting reports whether a restart of the running mod named mod waits
  // for its next frame or for its hold's release.
  [[nodiscard]] bool Restarting(std::string_view mod) const;

  // BoardVersion returns the active build's declared version of board. A
  // queued reload leaves the active declaration in place until it starts.
  [[nodiscard]] std::optional<uint32_t> BoardVersion(std::string_view mod,
                                                     std::string_view board) const;

  // Scope limits the running mod named mod to scope, as when one mod runs a
  // game for some of the server's players beside another. A limited mod sees
  // only its players, hears no event or hit about another player, and is
  // refused a request that addresses another player or, unless its scope
  // holds the world, changes the whole server. A hit between one of its
  // players and a player it does not serve is blocked. Each player it stops
  // serving leaves it as a disconnected player does. A scope that asks for
  // the world while another limited mod holds it is refused.
  [[nodiscard]] std::expected<void, std::string> Scope(std::string_view mod, WasmScope scope);

  // Provide answers mods' calls to service with extension, replacing the
  // service's earlier extension. An empty extension withdraws the service.
  void Provide(std::string service, WasmExtension extension);

  // ProvideLater takes mods' started calls to service with extension, which
  // answers each through its reply, replacing the service's earlier late
  // extension. An empty extension withdraws it. A mod's started call to a
  // service with only an extension from Provide is answered by that
  // extension in the next frame; a CallService to a service with only a late
  // extension is refused.
  void ProvideLater(std::string service, WasmLateExtension extension);

  // KeepSettings keeps players' settings in settings, which must stay valid
  // until the host is destroyed or keeps them elsewhere. A null settings
  // returns to the host's own, which last until it is destroyed.
  void KeepSettings(WasmSettings* settings);

  // KeepMetrics hands players' metric totals to metrics, which must stay
  // valid until the host is destroyed or hands them elsewhere. Without
  // metrics, each mod logs its players' totals.
  void KeepMetrics(WasmMetrics* metrics);

  // KeepFiles keeps the files mods write in dir, one directory per mod
  // named by its slug. Without a directory, mods read only the files their
  // builds ship and every write is refused.
  void KeepFiles(std::filesystem::path dir);

  // SettingChanged tells mod that a player changed a setting outside it,
  // such as on the player's profile, when the player is in the game. The
  // settings already hold the new value.
  void SettingChanged(std::string_view mod, uint64_t steam_id, std::string_view key,
                      std::string_view value);

  // AssignTeams supplies a mod's initial teams and observers by Steam ID.
  // Each seat applies on join or assignment change, survives a mod reload,
  // and leaves later team changes to the mod. An empty table releases it.
  [[nodiscard]] std::expected<void, std::string> AssignTeams(std::string_view mod,
                                                             const wasm::TeamAssignments& request);

  // SetRoles replaces the players' roles in the table's mod, or in every mod
  // without a table of its own when it names none. The mods read them on each
  // connection from their next event on. A table equal to the current one
  // changes nothing.
  void SetRoles(wasm::players::RolesTable roles);

  // ApplyControllers takes the controller frames that the player in slot's
  // own client streamed, oldest first; ended drops the player's controllers
  // after them, as when the client disconnects. The caller binds the stream
  // to the player: a frame applies to whatever slot it names. Frames for a
  // player no mod watches are dropped.
  void ApplyControllers(
      int32_t slot,
      const google::protobuf::RepeatedPtrField<wasm::controllers::ControllerFrame>& frames,
      bool ended);

  // Paused reports whether the game is paused, by the server's pause a mod
  // sets or by the game's own, which holds the match clock. It runs on the
  // engine thread. A game whose pause does not resolve returns an error, and
  // each call resolves it again, so a caller stops asking until the next
  // world.
  [[nodiscard]] std::expected<bool, std::string> Paused();

  // Call calls method of the service mod serves and returns the mod's answer.
  // A mod that is not running, serves no such service or fails returns an
  // error. A mod cannot be called while it is calling the host.
  [[nodiscard]] std::expected<std::string, std::string> Call(std::string_view mod,
                                                             std::string_view service,
                                                             std::string_view method,
                                                             std::string_view payload);

  // Command offers line to the running mods, in name order, as a console
  // command the player in slot sent from their game, and reports whether one
  // took it. The game itself never runs the line. The players' restart command
  // counts as taken by each mod it restarts.
  bool Command(int32_t slot, std::string_view line);

 private:
  struct Impl;
  std::unique_ptr<Impl> impl_;
};

}  // namespace modlock
