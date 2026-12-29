//go:build deps_only

#include "wasm/combat/projectiles.h"

#include <algorithm>
#include <cstring>
#include <string_view>

#include "wasm/fields/entity_fields.h"
#include "wasm/game/game.h"
#include "wasm/game/game_internal.h"

namespace modlock::wasm {

namespace {

// Watches reports whether options name a projectile.
bool Watches(const combat::ProjectileOptions& options, std::string_view name) {
  return !name.empty() && std::ranges::find(options.names(), name) != options.names().end();
}

}  // namespace

Projectiles::Projectiles(GameServices& services, Roster& players, Deliver deliver)
    : services_(services), players_(players), deliver_(std::move(deliver)) {
  services_.ProjectileSources().Add(this);
}

Projectiles::~Projectiles() {
  services_.ProjectileSources().Remove(this);
}

std::expected<void, std::string> Projectiles::WatchProjectiles(
    const combat::ProjectileOptions& request) {
  auto& watch = watch_.Hold(request);
  if (!watch.names().empty()) {
    services_.Projectiles();
  }
  return {};
}

void Projectiles::Frame() {
  // With no projectile watched, forget the ones seen.
  const auto* watch = watch_.Find();
  if (watch == nullptr || watch->names().empty()) {
    seen_.Forget();
    return;
  }

  // Note each watched projectile and report the new ones as launches.
  auto entities = gameinterop::ResolveLiveEntitySystem();
  if (!entities) {
    return;
  }
  const auto* prev = seen_.Find();
  std::set<uint32_t> seen;
  for (void* entity : gameinterop::EntityInstances(*entities)) {
    // Track each watched projectile.
    const auto name = gameinterop::DesignerName(entity);
    if (!Watches(*watch, name)) {
      continue;
    }
    const auto handle = gameinterop::ReferenceHandleOf(entity);
    if (!handle) {
      continue;
    }
    seen.insert(*handle);

    // Skip one already seen.
    auto& launches = launches_.Edit();
    if ((prev != nullptr && prev->contains(*handle)) || launches.size() >= kMaxChanges) {
      continue;
    }

    // Report the new one's launch with its owner and position.
    combat::LaunchEvent launch;
    launch.set_entity(*handle);
    launch.set_name(std::string(name));
    const auto [owner, player] = Owner(entity);
    launch.set_owner(owner);
    launch.set_player(player);
    if (const auto origin = Origin(services_, entity)) {
      SetVector(launch.mutable_position(), *origin);
    }
    launches.push_back(std::move(launch));
  }
  seen_.Hold(std::move(seen));
}

std::optional<combat::ImpactEvent> Projectiles::Watching(void* entity,
                                                         const gameinterop::TraceResult& contact) {
  // Only a watched projectile reports an impact.
  const auto* watch = watch_.Find();
  const auto name = gameinterop::DesignerName(entity);
  if (watch == nullptr || !Watches(*watch, name)) {
    return std::nullopt;
  }

  // Name the projectile and its owner.
  combat::ImpactEvent event;
  event.set_entity(gameinterop::ReferenceHandleOf(entity).value_or(0));
  event.set_name(std::string(name));
  const auto [owner, player] = Owner(entity);
  event.set_owner(owner);
  event.set_player(player);

  // Add the contact's path and what it hit. The path starts where the
  // projectile was before this tick's sweep.
  SetVector(event.mutable_start(), SweepOrigin(entity).value_or(contact.start));
  SetVector(event.mutable_end(), contact.end);
  SetVector(event.mutable_position(), contact.position);
  event.set_hit(HitEntity(contact.entity_handle));
  return event;
}

std::optional<gameinterop::TraceVector> Projectiles::SweepOrigin(void* entity) {
  auto field = services_.Field("CCitadelProjectile", "m_vLastAbsOrigin");
  if (!field) {
    return std::nullopt;
  }
  gameinterop::TraceVector origin{};
  std::memcpy(origin.data(), static_cast<unsigned char*>(entity) + field->offset, sizeof(origin));
  return origin;
}

std::pair<uint32_t, int32_t> Projectiles::Owner(void* entity) {
  // Read the entity's owner handle.
  auto field = services_.Field("CBaseEntity", "m_hOwnerEntity");
  if (!field) {
    return {0, -1};
  }
  uint32_t owner = 0;
  std::memcpy(&owner, static_cast<unsigned char*>(entity) + field->offset, sizeof(owner));
  if (owner == UINT32_MAX) {
    return {0, -1};
  }

  // Find the player whose pawn owns it.
  for (int32_t slot = 0; slot < gameinterop::kMaxPlayerSlots; ++slot) {
    const auto sample = players_.Observer().Observe(slot);
    if (sample && sample->pawn_handle == owner) {
      return {owner, slot};
    }
  }
  return {owner, -1};
}

bool Projectiles::KeepsMomentum() const {
  const auto* watch = watch_.Find();
  return watch != nullptr && watch->keep_momentum();
}

std::vector<ProjectileSource::HeroMotion> Projectiles::Motions() {
  std::vector<HeroMotion> motions;
  for (const auto& hero : players_.Heroes()) {
    if (hero.velocity) {
      motions.push_back({.pawn = hero.pawn, .velocity = *hero.velocity});
    }
  }
  return motions;
}

}  // namespace modlock::wasm
