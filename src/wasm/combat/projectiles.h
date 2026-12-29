#pragma once

#include <cstdint>
#include <expected>
#include <functional>
#include <optional>
#include <set>
#include <string>
#include <utility>
#include <vector>

#include "src/wasm/combat/combat.pb.h"
#include "wasm/core/hook_sources.h"
#include "wasm/core/lifetime.h"
#include "wasm/core/module.h"
#include "wasm/host_service.gen.h"
#include "wasm/players/roster.h"

namespace modlock::wasm {

class GameServices;

// Projectiles answers a mod's projectile watch: it reports each watched
// projectile's launch once, and each impact through the shared impact hook,
// which reads it as a projectile source while it lives.
class Projectiles final : public Module, private ProjectileSource, public ProjectilesCalls {
 public:
  // Deliver hands a watched impact to the mod, inside the game's impact.
  using Deliver = std::function<void(const combat::ImpactEvent&)>;

  // services and players outlive the projectiles, and deliver stays callable
  // while they live.
  Projectiles(GameServices& services, Roster& players, Deliver deliver);
  ~Projectiles() override;

  Projectiles(const Projectiles&) = delete;
  Projectiles& operator=(const Projectiles&) = delete;

  std::expected<void, std::string> WatchProjectiles(
      const combat::ProjectileOptions& request) override;

  // TakeLaunches returns the watched projectiles that appeared since the last
  // call.
  std::vector<combat::LaunchEvent> TakeLaunches() {
    auto taken = launches_.Take();
    return taken ? std::move(*taken) : std::vector<combat::LaunchEvent>{};
  }

  // Frame queues a launch for each watched projectile that appeared since the
  // last frame.
  void Frame() override;

 private:
  std::optional<combat::ImpactEvent> Watching(void* entity,
                                              const gameinterop::TraceResult& contact) override;
  bool KeepsMomentum() const override;
  std::vector<HeroMotion> Motions() override;

  void Impacted(const combat::ImpactEvent& event) override { deliver_(event); }

  // SweepOrigin returns where the projectile was before this tick's sweep,
  // the origin of the trace that found its contact.
  std::optional<gameinterop::TraceVector> SweepOrigin(void* entity);

  // Owner returns a projectile's owning entity and the slot of the player
  // whose hero it is, or -1.
  std::pair<uint32_t, int32_t> Owner(void* entity);

  GameServices& services_;
  Roster& players_;
  Deliver deliver_;
  // watch_ is the mod's projectile watch. seen_ holds the watched projectiles
  // of the last frame, and launches_ queues the new ones until the mod takes
  // them.
  Single<combat::ProjectileOptions, WorldLife{.world_ending = kKeep, .clear = kDrop}> watch_{*this};
  Single<std::set<uint32_t>, WorldLife{.world_ending = kKeep, .clear = kKeep}> seen_{*this};
  Single<std::vector<combat::LaunchEvent>, WorldLife{.world_ending = kKeep, .clear = kDrop}>
      launches_{*this};
};

}  // namespace modlock::wasm
