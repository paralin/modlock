//go:build deps_only

#include "wasm/combat/projectiles.h"

#include <algorithm>
#include <iostream>
#include <string_view>

#include "modlock/gameinterop/connection_tracker.h"
#include "modlock/gameinterop/entity_abi.h"
#include "try.h"
#include "wasm/core/values.h"
#include "wasm/world/entity_fields.h"

namespace modlock::wasm {

namespace {

// Watches reports whether options name a projectile.
bool Watches(const combat::ProjectileOptions& options, std::string_view name) {
  return !name.empty() && std::ranges::find(options.names(), name) != options.names().end();
}

}  // namespace

void Impacts::Want() {
  // Install the hook once the world is ready for impacts.
  wanted_ = true;
  if (hook_ || !world_ready_) {
    return;
  }
  auto image = services_.image();
  if (!image) {
    return;
  }
  auto hook = gameinterop::ProjectileImpactHook::Install(
      **image, [this](void* entity, const auto& contact, const auto& native) {
        Impact(entity, contact, native);
      });
  if (!hook) {
    std::cerr << "mod projectiles: " << hook.error() << '\n';
    return;
  }
  hook_ = std::move(*hook);
}

void Impacts::WorldReady() {
  world_ready_ = true;
  if (wanted_) {
    Want();
  }
}

void Impacts::Impact(void* entity, const gameinterop::TraceResult& contact,
                     const gameinterop::ProjectileImpactHook::NativeImpact& native) {
  // Collect the mods that watch this projectile.
  std::vector<std::pair<Projectiles*, combat::ImpactEvent>> watching;
  bool keep = false;
  for (auto* projectiles : *this) {
    if (auto event = projectiles->Watching(entity, contact)) {
      keep |= projectiles->KeepsMomentum();
      watching.emplace_back(projectiles, std::move(*event));
    }
  }

  // The game's explosion replaces the motion of heroes near it, even with no
  // push of its own.
  std::vector<Roster::Hero> heroes;
  if (keep) {
    heroes = watching.front().first->Heroes();
  }
  native();
  for (const auto& hero : heroes) {
    if (hero.velocity) {
      gameinterop::SetEntityVelocity(hero.pawn, *hero.velocity);
    }
  }

  // Tell each watching mod, if it is still loaded.
  for (auto& [projectiles, event] : watching) {
    if (Contains(projectiles)) {
      projectiles->Impacted(event);
    }
  }
}

Result<> Projectiles::WatchProjectiles(const combat::ProjectileOptions& request) {
  watch_ = request;
  if (!watch_.names().empty()) {
    impacts_.Want();
  }
  return {};
}

void Projectiles::Clear() {
  watch_.Clear();
  launches_.clear();
}

void Projectiles::Frame() {
  // With no projectile watched, forget the ones seen.
  if (watch_.names().empty()) {
    seen_.clear();
    return;
  }

  // Note each watched projectile and report the new ones as launches.
  auto entities = gameinterop::ResolveLiveEntitySystem();
  if (!entities) {
    return;
  }
  std::set<uint32_t> seen;
  for (void* entity : gameinterop::EntityInstances(*entities)) {
    // Track each watched projectile.
    const auto name = gameinterop::DesignerName(entity);
    if (!Watches(watch_, name)) {
      continue;
    }
    const auto handle = gameinterop::ReferenceHandleOf(entity);
    if (!handle) {
      continue;
    }
    seen.insert(*handle);

    // Skip one already seen.
    if (seen_.contains(*handle) || launches_.size() >= kMaxChanges) {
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
    launches_.push_back(std::move(launch));
  }
  seen_ = std::move(seen);
}

std::optional<combat::ImpactEvent> Projectiles::Watching(void* entity,
                                                         const gameinterop::TraceResult& contact) {
  // Only a watched projectile reports an impact.
  const auto name = gameinterop::DesignerName(entity);
  if (!Watches(watch_, name)) {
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
  return field ? std::optional(ReadAt<gameinterop::TraceVector>(entity, field->offset))
               : std::nullopt;
}

std::pair<uint32_t, int32_t> Projectiles::Owner(void* entity) {
  // Read the entity's owner handle.
  auto field = services_.Field("CBaseEntity", "m_hOwnerEntity");
  if (!field) {
    return {0, -1};
  }
  const auto owner = ReadAt<uint32_t>(entity, field->offset);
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

}  // namespace modlock::wasm
