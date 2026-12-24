#pragma once

#include <cstdint>
#include <functional>
#include <optional>
#include <set>
#include <string>
#include <string_view>
#include <utility>
#include <vector>

#include "modlock/gameinterop/projectile_impact_hook.h"
#include "src/wasm/combat/combat.pb.h"
#include "try.h"
#include "wasm/core/lifetime.h"
#include "wasm/core/module.h"
#include "wasm/core/services.h"
#include "wasm/core/sources.h"
#include "wasm/host_service.gen.h"
#include "wasm/players/roster.h"

namespace modlock::wasm {

class Projectiles;

// Impacts is the host-wide projectile impact hook. It runs the game's impact
// of each projectile and reports it to each mod that watches it. When one
// keeps momentum, every live hero gets back the motion it had before the
// game's explosion.
class Impacts : public Sources<Projectiles> {
 public:
  explicit Impacts(GameServices& services) : services_(services) {}

  // Want installs the hook once a world has loaded, or marks it wanted until
  // then.
  void Want();

  void WorldReady();

 private:
  void Impact(void* entity, const gameinterop::TraceResult& contact,
              const gameinterop::ProjectileImpactHook::NativeImpact& native);

  GameServices& services_;
  bool wanted_ = false;
  bool world_ready_ = false;
  std::optional<gameinterop::ProjectileImpactHook> hook_;
};

// Projectiles answers a mod's projectile watch: it reports each watched
// projectile's launch once, and each impact through the shared impact hook.
class Projectiles final : public Module, public ProjectilesCalls {
 public:
  // Deliver hands a watched impact to the mod, inside the game's impact.
  using Deliver = std::function<void(const combat::ImpactEvent&)>;

  // services, impacts and players outlive the projectiles, and deliver stays
  // callable while they live.
  Projectiles(GameServices& services, Impacts& impacts, Roster& players, Deliver deliver)
      : services_(services),
        impacts_(impacts),
        players_(players),
        deliver_(std::move(deliver)),
        registered_(impacts, this) {}

  Result<> WatchProjectiles(const combat::ProjectileOptions& request) override;

  // TakeLaunches returns the watched projectiles that appeared since the last
  // call.
  std::vector<combat::LaunchEvent> TakeLaunches() {
    return launches_.Take().value_or(std::vector<combat::LaunchEvent>{});
  }

  // Frame queues a launch for each watched projectile that appeared since the
  // last frame.
  void Frame() override;

  // Watching returns the impact event when the mod watches entity's impacts.
  std::optional<combat::ImpactEvent> Watching(void* entity,
                                              const gameinterop::TraceResult& contact);

  // KeepsMomentum reports whether the mod keeps heroes' motion through the
  // game's explosions.
  bool KeepsMomentum() const { return watch_ && watch_.Find()->keep_momentum(); }

  // Heroes returns every live hero this frame.
  std::vector<Roster::Hero> Heroes() { return players_.Heroes(); }

  // Impacted delivers a watched impact to the mod, inside the game's impact.
  void Impacted(const combat::ImpactEvent& event) { deliver_(event); }

 private:
  // SweepOrigin returns where the projectile was before this tick's sweep,
  // the origin of the trace that found its contact.
  std::optional<gameinterop::TraceVector> SweepOrigin(void* entity);

  // Watches reports whether the mod watches projectiles named name.
  bool Watches(std::string_view name) const;

  // Owner returns a projectile's owning entity and the slot of the player
  // whose hero it is, or -1.
  std::pair<uint32_t, int32_t> Owner(void* entity);

  GameServices& services_;
  Impacts& impacts_;
  Roster& players_;
  Deliver deliver_;
  // watch_ is the mod's projectile watch, held while it names a projectile.
  Single<combat::ProjectileOptions, WorldLife{.world_ending = kKeep, .clear = kDrop}> watch_{*this};
  // seen_ is the watched projectiles of the last frame. Frame forgets them
  // once nothing is watched, so a mod that watches again before then hears of
  // no projectile twice.
  Single<std::set<uint32_t>, WorldLife{.world_ending = kKeep, .clear = kKeep}> seen_{*this};
  // launches_ queues the new projectiles until the mod takes them.
  Single<std::vector<combat::LaunchEvent>, WorldLife{.world_ending = kKeep, .clear = kDrop}>
      launches_{*this};
  Registration<Projectiles> registered_;
};

}  // namespace modlock::wasm
