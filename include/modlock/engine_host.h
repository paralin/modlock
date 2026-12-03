#pragma once

#include <expected>
#include <filesystem>
#include <functional>
#include <memory>
#include <string>
#include <string_view>
#include <vector>

#include "modlock/export.h"
#include "modlock/gameinterop/client_command_hook.h"
#include "modlock/gameinterop/combat_events.h"
#include "modlock/gameinterop/connection_tracker.h"
#include "modlock/gameinterop/hero_initialization.h"
#include "modlock/gameinterop/native_chat_hook.h"
#include "modlock/gameinterop/native_ping_filter.h"
#include "modlock/gameinterop/native_trace.h"
#include "modlock/gameinterop/stamina_observer.h"
#include "modlock/host_app/game_paths.h"
#include "modlock/net/listen_boot.h"
#include "modlock/subscription.h"

namespace modlock {

// EngineHost owns game modules and each native hook exactly once. Plugins borrow
// its engine capabilities and own subscriptions; they never own the engine loop.
// The host outlives every plugin and subscription. Engine operations and callbacks
// run on the engine thread; Stop and destruction follow the engine's return.
class MODLOCK_API EngineHost {
 public:
  EngineHost();
  ~EngineHost();
  EngineHost(const EngineHost&) = delete;
  EngineHost& operator=(const EngineHost&) = delete;

  // Open validates a game installation and loads the server's modules, once.
  std::expected<void, std::string> Open(const std::filesystem::path& game_dir);
  // Opened reports whether Open loaded the game; until it does, no game
  // runs and no game event fires.
  bool Opened() const;
  const host_app::GamePaths& Paths() const;

  // Run hands control to the engine until it exits, then invalidates world views.
  std::expected<int, std::string> Run(const net::LaunchConfig& launch);
  const std::expected<int, std::string>& Result() const;

  // Event subscriptions dispatch in registration order. A true command,
  // damage, ping or respawn decision claims that operation and ends its
  // dispatch; a claimed ping is dropped for every recipient. Ping handlers
  // that pass add to the slots that get the ping without its voice line.
  std::expected<Subscription, std::string> OnFrame(std::function<void()> callback);
  std::expected<Subscription, std::string> OnChat(gameinterop::NativeChatHook::Handler callback);
  std::expected<Subscription, std::string> OnPing(gameinterop::NativePingFilter::Handler callback);
  // Posts returns the server's user message filter, installing it on first
  // use, for a route such as an effect filter to register with. The filter
  // lives as long as the host.
  std::expected<gameinterop::NativePostFilter*, std::string> Posts();
  std::expected<Subscription, std::string> OnCommand(
      std::function<bool(int32_t, std::string_view)> callback);
  // OnTeamChoice routes a player's changeteam for a playing side that no
  // command callback claimed: the first callback that returns true sets the
  // side, 2 or 3, the game's own changeteam then takes.
  std::expected<Subscription, std::string> OnTeamChoice(
      gameinterop::ClientCommandHook::TeamRoute callback);
  std::expected<Subscription, std::string> OnCombat(
      gameinterop::CombatEventsHook::Handler callback,
      std::function<bool(const gameinterop::DamageContactEvent&)> suppress_damage = {},
      gameinterop::AdjustDamage adjust_damage = {});
  // WatchModifierEvent adds the game's modifier event with this EModifierEvent
  // name, such as MODIFIER_EVENT_ABILITY_CAST_STARTED, to what every OnCombat
  // callback hears as kModifierFired, and returns the running game's value
  // for it. It needs the hook OnCombat installs, and a watch lasts until
  // UnwatchModifierEvent is called with the value; a callback ignores the
  // values it did not ask for.
  std::expected<uint32_t, std::string> WatchModifierEvent(std::string_view name);
  // UnwatchModifierEvent ends one watch of the value WatchModifierEvent
  // returned, so the game stops reporting the event once no watch remains.
  void UnwatchModifierEvent(uint32_t id);
  // ObservedInteractions reports which interactions the combat hook OnCombat
  // installed delivers; none before it is installed.
  gameinterop::ObservedInteractions ObservedInteractions() const;
  std::expected<Subscription, std::string> OnConnection(
      std::shared_ptr<gameinterop::ConnectionEventSink> sink);
  // OnWorld runs before as each world's map starts loading and after once it
  // is ready; a world already ready runs after during the call.
  std::expected<Subscription, std::string> OnWorld(std::function<void(std::string_view)> before,
                                                   std::function<void(std::string_view)> after);
  std::expected<Subscription, std::string> OnRespawn(std::function<bool(uint32_t)> blocked);
  // OnWorldEnding runs before INetworkGameServer::Shutdown destroys the world.
  // Remove plugin entities here; Stop releases subscriptions after engine return.
  std::expected<Subscription, std::string> OnWorldEnding(std::function<void()> callback);
  // OnHeroReady gives each consumer its own one-use readiness queue.
  std::expected<Subscription, std::string> OnHeroReady(gameinterop::HeroReadiness& readiness);
  // ObservePawnAssignment enables the optional engine assignment diagnostic once.
  std::expected<void, std::string> ObservePawnAssignment();

  // Trace and Stamina share their installed native hooks across consumers.
  // Returned views remain valid until host destruction and carry their native
  // world-invalidation contracts.
  std::expected<gameinterop::NativeTrace*, std::string> Trace();
  std::expected<gameinterop::StaminaObserver*, std::string> Stamina();

  // Precache contributes engine resource names to the next session manifest.
  // Resource selection belongs to the plugin; the framework deduplicates them.
  std::expected<void, std::string> Precache(std::vector<std::string> heroes,
                                            std::vector<std::string> resources);
  // PrecachePending reports whether Precache named a hero or resource that
  // the loaded world lacks: no session manifest has registered it since.
  // Such a name reaches the game only when a map loads, so a host that needs
  // it, such as one starting another mod, reloads the map; once registered, a
  // name stays in every later manifest and never makes this true again.
  [[nodiscard]] bool PrecachePending() const;

  // AdvertiseAddons offers comma-separated content addon names to every
  // connecting client, once per host, before Run starts the listen server.
  std::expected<void, std::string> AdvertiseAddons(std::string addons);

 private:
  std::expected<void, std::string> EnsureWorldHook();
  // EnsureConnectionHook installs the tracker that chat and command hooks
  // consult to admit only connected players.
  std::expected<void, std::string> EnsureConnectionHook();
  // EnsureCommandHook installs the client command hook that OnCommand and
  // OnTeamChoice share.
  std::expected<void, std::string> EnsureCommandHook();
  // KeepSeats clears ended seats and releases seats away too long, each frame.
  void KeepSeats();
  struct Impl;
  std::unique_ptr<Impl> impl_;
};

}  // namespace modlock
