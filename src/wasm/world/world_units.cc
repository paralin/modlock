#include <cstdint>
#include <expected>
#include <optional>
#include <string>
#include <utility>

#include "wasm/entity_rules.h"
#include "wasm/game/game_internal.h"
#include "wasm/world/world.h"

namespace modlock::wasm {

namespace {

// kUrn is both the designer name and the game data entry of the urn. kPickup
// is the designer name of every other pickup, and kMovementPickup the entry of
// the movement buff.
constexpr char kUrn[] = "citadel_item_pickup_idol";
constexpr char kPickup[] = "citadel_item_pickup";
constexpr char kMovementPickup[] = "movement_powerup_pickup";

}  // namespace

std::expected<npcs::NpcResponse, std::string> World::SpawnNpc(const npcs::NpcOptions& request) {
  // Refuse a class that runs console lines, then resolve the world.
  if (auto refused = RefuseEntityClass(request.class_name()); !refused.empty()) {
    return std::unexpected(std::move(refused));
  }
  auto world = Entities();
  if (!world) {
    return std::unexpected(world.error());
  }

  // Describe the NPC, defaulting its maximum health to its health.
  const int32_t max_health = request.max_health() == 0 ? request.health() : request.max_health();
  gameinterop::WorldEntities::Target target{
      .designer_name = request.class_name(),
      .subclass_id =
          request.unit().empty() ? 0 : gameinterop::WorldEntities::SubclassId(request.unit()),
      .team = request.team(),
      .position = Floats(request.position()),
      .facing = Floats(request.facing()),
      .velocity = {},
      .health = request.health(),
      .max_health = max_health,
      .lane = request.has_lane() ? std::optional(request.lane()) : std::nullopt,
  };

  // Spawn the NPC and remember it as the mod's own.
  auto entity = (*world)->Spawn(target, WriteBeforeSpawn(request.fields()));
  if (!entity) {
    return std::unexpected(entity.error());
  }
  placed_.insert_or_assign(*entity, Unit{});
  spawned_ = true;
  npcs::NpcResponse response;
  response.set_npc(*entity);
  return response;
}

std::expected<npcs::NpcStateResponse, std::string> World::ReadNpc(const npcs::NpcRequest& request) {
  // Read the NPC's state.
  auto world = Entities();
  if (!world) {
    return std::unexpected(world.error());
  }
  auto sample = (*world)->ReadNpc(request.npc());
  if (!sample) {
    return std::unexpected(sample.error());
  }

  // An NPC that is gone reads as an empty state.
  npcs::NpcStateResponse response;
  if (!*sample) {
    return response;
  }

  // Copy the NPC's state into the response.
  const auto& state = (*sample)->state;
  auto* npc = response.mutable_state();
  SetVector(npc->mutable_position(), state.position);
  SetAngles(npc->mutable_facing(), state.facing);
  npc->set_health(state.health);
  npc->set_max_health(state.max_health);
  npc->set_team(state.team);
  return response;
}

std::expected<entities::AliveResponse, std::string> World::MoveNpc(
    const npcs::MoveNpcRequest& request) {
  // This call moves any live unit, such as one the map placed.
  Pose pose{.position = request.position(), .facing = {}, .velocity = {}};
  if (request.has_facing()) {
    pose.facing = request.facing();
  }
  if (request.has_velocity()) {
    pose.velocity = Floats(request.velocity());
  }
  const auto dropped = DropNonfinite(pose);
  const auto moved = MoveUnit(request.npc(), pose);
  if (moved && *moved) {
    WarnDropped("MoveNpc", dropped);
  }
  return Alive(moved);
}

std::expected<entities::AliveResponse, std::string> World::SetNpcHealth(
    const npcs::SetNpcHealthRequest& request) {
  const int32_t max_health = request.has_max_health() ? request.max_health() : request.health();
  return Alive(Entities().and_then(
      [&](auto* world) { return world->SetHealth(request.npc(), request.health(), max_health); }));
}

std::expected<entities::AliveResponse, std::string> World::RemoveNpc(
    const npcs::NpcRequest& request) {
  return Alive(Remove(request.npc()));
}

std::expected<entities::PickupResponse, std::string> World::CreatePickup(
    const entities::CreatePickupRequest& request) {
  // Resolve the world.
  auto world = Entities();
  if (!world) {
    return std::unexpected(world.error());
  }

  // A pickup reads its aura from its game data entry. The urn's entry shares
  // its designer name; a movement buff names the movement pickup entry.
  const bool urn = request.kind() == entities::PICKUP_KIND_URN;
  gameinterop::WorldEntities::Target target{
      .designer_name = urn ? kUrn : kPickup,
      .subclass_id = gameinterop::WorldEntities::SubclassId(urn ? kUrn : kMovementPickup),
      .team = 0,
      .position = Floats(request.position()),
      .facing = {},
      .velocity = {},
      .health = 0,
      .max_health = 0,
      .lane = std::nullopt,
  };

  // Create the pickup and remember it as the mod's own.
  auto entity = (*world)->CreateEntity(target, {});
  if (!entity) {
    return std::unexpected(entity.error());
  }
  placed_.insert_or_assign(*entity, Plain{});
  entities::PickupResponse response;
  response.set_pickup(*entity);
  return response;
}

std::expected<entities::AliveResponse, std::string> World::PickupPresent(
    const entities::PickupRequest& request) {
  return Alive(Entities().and_then([&](auto* world) { return world->Exists(request.pickup()); }));
}

std::expected<entities::AliveResponse, std::string> World::RemovePickup(
    const entities::PickupRequest& request) {
  return Alive(Remove(request.pickup()));
}

}  // namespace modlock::wasm
