#include "wasm/world/world.h"

#include <algorithm>
#include <array>
#include <cctype>
#include <chrono>
#include <cstring>
#include <deque>
#include <optional>
#include <string_view>
#include <utility>
#include <vector>

#include "modlock/gameinterop/console_variables.h"
#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/keyvalues.h"
#include "try.h"
#include "wasm/core/services.h"
#include "wasm/core/text_values.h"
#include "wasm/core/values.h"
#include "wasm/rules.gen.h"
#include "wasm/world/entity_fields.h"

namespace modlock::wasm {

namespace {

// EqualsInput reports whether name is input in any case, as Source matches
// input names.
bool EqualsInput(std::string_view name, std::string_view input) {
  return std::ranges::equal(name, input, [](char a, char b) {
    return std::tolower(static_cast<unsigned char>(a)) ==
           std::tolower(static_cast<unsigned char>(b));
  });
}

// Value converts an entity value to the world's form, or nothing when it has
// none. The result borrows value's text.
std::optional<gameinterop::EntityValue> Value(const entities::EntityValue& value) {
  switch (value.value_case()) {
    case entities::EntityValue::kBoolean:
      return value.boolean();
    case entities::EntityValue::kInteger:
      return value.integer();
    case entities::EntityValue::kNumber:
      return value.number();
    case entities::EntityValue::kText:
      return std::string_view(value.text());
    case entities::EntityValue::kVector: {
      const auto [x, y, z] = Floats(value.vector());
      return gameinterop::KeyValueVector{x, y, z};
    }
    case entities::EntityValue::kColor: {
      const uint32_t color = value.color();
      return gameinterop::KeyValueColor{
          static_cast<uint8_t>(color >> 24), static_cast<uint8_t>(color >> 16),
          static_cast<uint8_t>(color >> 8), static_cast<uint8_t>(color)};
    }
    case entities::EntityValue::VALUE_NOT_SET:
      break;
  }
  return std::nullopt;
}

// KeyValues converts spawn key values to the world's form, writing the mod's
// content addon in place of each {addon} in a text value. The result borrows
// the text of pairs, and of filled, which holds each text value it rewrote.
Result<std::vector<gameinterop::EntityKeyValue>> KeyValues(
    const google::protobuf::RepeatedPtrField<entities::KeyValue>& pairs, const World& world,
    std::deque<std::string>& filled) {
  // Convert each pair, failing on a refused key or a pair with no value.
  std::vector<gameinterop::EntityKeyValue> result;
  result.reserve(pairs.size());
  for (const auto& pair : pairs) {
    // Refuse a key that names a console line or a script, then convert the
    // pair's value.
    if (auto refused = rules::RefuseKeyValue(pair.key()); !refused.empty()) {
      return std::unexpected(std::move(refused));
    }
    auto value = Value(pair.value());
    if (!value) {
      return std::unexpected("key value " + pair.key() + " has no value");
    }

    // Name the mod's content addon in a text value.
    const auto* text = std::get_if<std::string_view>(&*value);
    if (text && text->find(kAddonToken) != std::string_view::npos) {
      *value = std::string_view(filled.emplace_back(world.WithAddon(std::string(*text))));
    }
    result.push_back({.key = pair.key(), .value = *value});
  }
  return result;
}

// Alive answers whether the entity a call acted on is still there.
Result<entities::AliveResponse> Alive(Result<bool> alive) {
  MODLOCK_CHECK(alive);
  entities::AliveResponse response;
  response.set_alive(*alive);
  return response;
}

}  // namespace

Result<gameinterop::WorldEntities*> World::Entities() {
  if (!entities_) {
    // Build the world's entities on the host's resolved calls.
    MODLOCK_TRY(calls, services_.EntityCalls());
    entities_.emplace(**calls);
  }
  return &*entities_;
}

void World::Frame() {
  // Forget the limits of the removed entities that are gone by now.
  if (auto system = services_.EntitySystem()) {
    placed_.Prune([&](uint32_t entity) { return AtIndex(*system, entity); });
  }
  services_.SweepEffects(std::chrono::steady_clock::now());

  // Finish the entities spawned this frame together.
  if (spawned_ && entities_) {
    entities_->FinishSpawns();
  }
  spawned_ = false;
}

void World::AfterWorldEnding() {
  entities_.reset();
  services_.InvalidateEffects();
  spawned_ = false;
}

void World::Withhold(gameinterop::TransmitSet& set, const Sight&) {
  // Without a loaded world nothing hangs below an entity.
  auto system = services_.EntitySystem();
  if (!system) {
    return;
  }
  placed_.Withhold(
      set, [&](uint32_t entity) { return AtIndex(*system, entity); },
      [this](uint32_t entity, auto visit) {
        if (auto entities = Entities()) {
          (*entities)->ForEachDescendant(entity, visit);
        }
      });
}

std::string World::WithAddon(std::string text) const {
  return wasm::WithAddon(std::move(text), addon_);
}

Result<objects::ObjectResponse> World::CreateModel(const objects::ModelOptions& request) {
  // Resolve the effect factory.
  MODLOCK_TRY(effects, services_.Effects());

  // Create the model and keep it as one of the mod's objects.
  render::WorldModelSettings settings{
      .resource = WithAddon(request.resource()),
      .origin = request.position(),
      .angles = Floats(request.facing()),
      .scale = request.scale() == 0 ? 1 : request.scale(),
      // The factory reads red from the low byte, as 0xAABBGGRR.
      .color_rgba = request.color() == 0 ? UINT32_MAX : std::byteswap(request.color()),
      .glow = request.glow(),
      .solid = request.solid(),
  };
  MODLOCK_TRY(model, (*effects)->CreateModel(settings));
  return Keep(std::move(*model));
}

Result<objects::ObjectResponse> World::CreateText(const objects::TextOptions& request) {
  // Resolve the text factory.
  MODLOCK_TRY(text, services_.Text());

  // Create the text and keep it as one of the mod's objects.
  render::WorldTextStyle style{
      .font_size = request.font_size() == 0 ? 100 : request.font_size(),
      // The entity takes its color as 0xAABBGGRR.
      .color_abgr = request.color() == 0 ? UINT32_MAX : std::byteswap(request.color()),
      .face_camera = request.face_camera(),
      .scale = request.scale() == 0 ? 1 : request.scale(),
      .justify_horizontal = static_cast<std::uint32_t>(request.align()),
      .justify_vertical = static_cast<std::uint32_t>(request.vertical_align()),
  };
  MODLOCK_TRY(entity, (*text)->Create(request.text(), request.position(), request.facing(), style));
  return Keep(std::move(*entity));
}

Result<> World::MoveObject(const objects::MoveObjectRequest& request) {
  MODLOCK_TRY(object, placed_.Find(request.object(), true));
  auto& body = (*object)->body;
  if (auto* model = std::get_if<std::unique_ptr<render::WorldEffect>>(&body)) {
    std::optional<std::array<float, 3>> angles;
    if (request.has_facing()) {
      angles = Floats(request.facing());
    }
    (*model)->Move(request.position(), angles);
  } else {
    std::optional<geometry::EulerAngles> facing;
    if (request.has_facing()) {
      facing = request.facing();
    } else {
      facing = geometry::EulerAngles{};
    }
    std::get<std::unique_ptr<render::WorldTextEntity>>(body)->SetOrigin(request.position(), facing);
  }
  return {};
}

Result<> World::SetText(const objects::SetTextRequest& request) {
  return placed_.SetText(request.object(), request.text());
}

Result<> World::SetObjectHidden(const objects::SetObjectHiddenRequest& request) {
  MODLOCK_TRY(object, placed_.Find(request.object(), true));
  if (request.hidden()) {
    MODLOCK_CHECK(sight_.Transmit());
  }
  placed_.SetHidden(**object, request.player(), request.hidden());
  return {};
}

Result<> World::RemoveObject(const objects::ObjectRequest& request) {
  return placed_.RemoveObject(request.object());
}

Result<> World::ShowObjectOnlyTo(const objects::ShowObjectOnlyToRequest& request) {
  MODLOCK_TRY(object, placed_.Find(request.object(), true));
  MODLOCK_TRY(slots, SlotBits(request.players()));
  MODLOCK_CHECK(sight_.Transmit());
  placed_.ShowOnlyTo(**object, *slots);
  return {};
}

Result<> World::ShowObjectToAll(const objects::ObjectRequest& request) {
  MODLOCK_TRY(object, placed_.Find(request.object(), true));
  placed_.ShowToAll(**object);
  return {};
}

Result<entities::EntityResponse> World::ObjectEntity(const objects::ObjectRequest& request) {
  MODLOCK_TRY(object, placed_.Find(request.object(), true));
  auto* effect = std::get_if<std::unique_ptr<render::WorldEffect>>(&(*object)->body);
  if (effect == nullptr) {
    return std::unexpected("the object is text, which has no entity");
  }
  auto handle = (*effect)->Handle();
  if (!handle) {
    return std::unexpected("the object is no longer live");
  }
  entities::EntityResponse response;
  response.set_entity(*handle);
  return response;
}

Result<players::BotResponse> World::AddBot(const players::BotOptions& request) {
  // Resolve the hero and the bot service.
  MODLOCK_TRY(heroes, services_.heroes());
  MODLOCK_TRY(hero, FindHero(**heroes, request));
  MODLOCK_TRY(bots, services_.bots());

  // Create the bot and keep it, so it goes with the mod.
  auto slot = (*bots)->creation.Create(request.name().c_str(), request.team(),
                                       static_cast<uint32_t>(hero->id), Floats(request.position()));
  if (!slot) {
    return std::unexpected(TeamFull(request.team()).value_or(slot.error()));
  }
  bots_.Add(*slot);
  players::BotResponse response;
  response.set_player(*slot);
  return response;
}

std::optional<std::string> World::TeamFull(int32_t team) {
  // Read what the game compares; without any of it, the reason stays unknown.
  auto variables = gameinterop::ConsoleVariables::Resolve();
  if (!variables) {
    return std::nullopt;
  }
  auto size = variables->ReadInt32("citadel_team_size");
  auto field = services_.Field("CBaseEntity", "m_iTeamNum");
  auto world = Entities();
  if (!size || !field || !world) {
    return std::nullopt;
  }
  auto controllers = (*world)->Find("citadel_player_controller");
  if (!controllers) {
    return std::nullopt;
  }

  // Count the team's players and bots, with a hero or without one.
  int32_t members = 0;
  for (const auto handle : *controllers) {
    auto controller = LiveEntity(handle);
    if (!controller) {
      continue;
    }
    uint8_t on = 0;
    std::memcpy(&on, static_cast<unsigned char*>(*controller) + field->offset, sizeof(on));
    members += on == team ? 1 : 0;
  }
  if (members < *size) {
    return std::nullopt;
  }
  return "team " + std::to_string(team) + " is full: it has " + std::to_string(members) +
         " players and bots, and citadel_team_size is " + std::to_string(*size);
}

Result<> World::RemoveBot(const players::PlayerRequest& request) {
  return bots_.Remove(request.player());
}

Result<> World::Disconnect(int32_t slot) {
  MODLOCK_TRY(server, services_.server());
  if (!(*server)->DisconnectClient(slot, gameinterop::kDisconnectKicked, "removed by its mod")) {
    return std::unexpected("the server cannot disconnect clients");
  }
  return {};
}

Result<> World::Precache(const PrecacheOptions& request) {
  std::vector<std::string> resources;
  resources.reserve(request.resources().size());
  for (const auto& resource : request.resources()) {
    resources.push_back(WithAddon(resource));
  }
  return engine_->Precache({request.heroes().begin(), request.heroes().end()},
                           std::move(resources));
}

gameinterop::WorldEntities::Prepare World::WriteBeforeSpawn(
    const google::protobuf::RepeatedPtrField<fields::FieldWrite>& fields) {
  // The entity is not networked yet, so its fields need no change notice.
  return [this, &fields](void* created) -> Result<> {
    for (const auto& write : fields) {
      MODLOCK_CHECK(StoreField(services_, created, write.class_name(), write.field(), write.type(),
                               write.value(), mod_, addon_));
    }
    return {};
  };
}

Result<entities::EntityResponse> World::CreateEntity(const entities::EntityOptions& request) {
  // Refuse a class that runs console lines, then resolve the world and the
  // requested key values.
  if (auto refused = rules::RefuseEntityClass(request.designer_name()); !refused.empty()) {
    return std::unexpected(std::move(refused));
  }
  MODLOCK_CHECK(Entities());
  std::deque<std::string> filled;
  MODLOCK_TRY(key_values, KeyValues(request.key_values(), *this, filled));

  // Describe the entity to create.
  const auto subclass =
      request.subclass().empty() ? 0 : gameinterop::WorldEntities::SubclassId(request.subclass());
  gameinterop::WorldEntities::Target target{
      .designer_name = request.designer_name(),
      .subclass_id = subclass,
      .team = request.team(),
      .position = Floats(request.position()),
      .facing = Floats(request.facing()),
      .velocity = {},
      .health = 0,
      .max_health = 0,
      .lane = std::nullopt,
  };

  // Create the entity and return it.
  MODLOCK_TRY(entity, CreateEntity(target, *key_values, WriteBeforeSpawn(request.fields()),
                                   request.transmit_always()));
  entities::EntityResponse response;
  response.set_entity(*entity);
  return response;
}

Result<uint32_t> World::CreateEntity(const gameinterop::WorldEntities::Target& target,
                                     std::span<const gameinterop::EntityKeyValue> key_values,
                                     const gameinterop::WorldEntities::Prepare& prepare,
                                     bool transmit_always) {
  // Create the entity, sent to every client when asked.
  MODLOCK_TRY(world, Entities());
  MODLOCK_TRY(entity, (*world)->CreateEntity(target, key_values, prepare));
  if (transmit_always) {
    auto sent = (*world)->TransmitAlways(*entity);
    if (!sent || !*sent) {
      static_cast<void>((*world)->RemoveEntity(*entity));
      return std::unexpected(sent ? target.designer_name + " did not survive its spawn"
                                  : sent.error());
    }
  }

  // Keep the entity as the mod's own.
  placed_.AddEntity(*entity);
  return *entity;
}

Result<entities::AliveResponse> World::FireInput(const entities::FireInputRequest& request) {
  std::optional<uint32_t> activator;
  if (request.has_activator()) {
    activator = request.activator();
  }
  return Alive(FireInput(request.entity(), request.input(), Value(request.value()), activator));
}

Result<bool> World::FireInput(uint32_t entity, const std::string& input,
                              const std::optional<gameinterop::EntityValue>& value,
                              std::optional<uint32_t> activator) {
  // Refuse an input that rewires an entity or runs a script, and any input to
  // a live entity whose class runs console lines, such as one a map placed.
  // An entity that is gone is left to the world, which reports it so.
  if (auto refused = rules::RefuseInput(input); !refused.empty()) {
    return std::unexpected(std::move(refused));
  }
  if (auto target = LiveEntity(entity)) {
    if (auto refused = rules::RefuseEntityClass(gameinterop::DesignerName(*target));
        !refused.empty()) {
      return std::unexpected(std::move(refused));
    }
  }

  // The first rescale of an entity the mod did not create records the scale
  // it had, which a stop puts back. Source matches input names in any case.
  MODLOCK_TRY(world, Entities());
  if (!placed_.Contains(entity) && !scaled_.Contains(entity) &&
      EqualsInput(input, "SetAbsScale")) {
    fields::ReadFieldRequest read;
    read.set_entity(entity);
    read.set_class_name("CGameSceneNode");
    read.set_field("m_flScale");
    read.set_type(fields::FIELD_TYPE_FLOAT32);
    if (auto scale = ReadEntityField(services_, read);
        scale && scale->value().value_case() == fields::FieldValue::kNumber) {
      scaled_.Hold(entity, static_cast<float>(scale->value().number()));
    }
  }

  // Fire the input on the entity, from its activator when given.
  return (*world)->FireInput(entity, input, value, activator);
}

Result<entities::AliveResponse> World::RemoveEntity(const entities::EntityRequest& request) {
  return Alive(RemoveEntity(request.entity()));
}

Result<bool> World::RemoveEntity(uint32_t entity) {
  // Only the mod's own entities are removed, so a stale or mistaken handle
  // cannot take a player or the map's entities out of the world.
  MODLOCK_TRY(thing, placed_.Find(entity));
  if (!std::holds_alternative<std::monostate>((*thing)->body)) {
    std::visit(
        [](auto& wrapper) {
          if constexpr (requires { wrapper->Remove(); }) {
            wrapper->Remove();
          }
        },
        (*thing)->body);
    placed_.Retire(entity);
    return true;
  }
  MODLOCK_TRY(world, Entities());
  MODLOCK_TRY(alive, (*world)->RemoveEntity(entity));
  placed_.Retire(entity);
  return *alive;
}

Result<> World::SetEntityHidden(const entities::SetEntityHiddenRequest& request) {
  MODLOCK_TRY(thing, placed_.Find(request.entity()));
  if (request.hidden()) {
    MODLOCK_CHECK(sight_.Transmit());
  }
  placed_.SetHidden(**thing, request.player(), request.hidden());
  return {};
}

Result<> World::ShowEntityOnlyTo(const entities::ShowEntityOnlyToRequest& request) {
  MODLOCK_CHECK(placed_.Find(request.entity()));
  MODLOCK_TRY(slots, SlotBits(request.players()));
  return ShowEntityOnlyTo(request.entity(), *slots);
}

Result<> World::ShowEntityOnlyTo(uint32_t entity, uint64_t slots) {
  // Only the mod's own entities take an audience, so a mod cannot keep a
  // player's hero or the map's entities from a client.
  MODLOCK_TRY(thing, placed_.Find(entity));

  // The engine sends only what its transmit pass allows, so an audience
  // needs the shared transmit hook.
  MODLOCK_CHECK(sight_.Transmit());
  placed_.ShowOnlyTo(**thing, slots);
  return {};
}

Result<> World::ShowEntityToAll(const entities::EntityRequest& request) {
  MODLOCK_TRY(thing, placed_.Find(request.entity()));
  placed_.ShowToAll(**thing);
  return {};
}

Result<npcs::NpcResponse> World::SpawnNpc(const npcs::NpcOptions& request) {
  // Refuse a class that runs console lines, then resolve the world.
  if (auto refused = rules::RefuseEntityClass(request.class_name()); !refused.empty()) {
    return std::unexpected(std::move(refused));
  }
  MODLOCK_TRY(world, Entities());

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

  // Spawn the NPC and keep it as the mod's own.
  MODLOCK_TRY(entity, (*world)->Spawn(target, WriteBeforeSpawn(request.fields())));
  placed_.AddEntity(*entity, PlacedThing::Kind::kUnit);
  spawned_ = true;
  npcs::NpcResponse response;
  response.set_npc(*entity);
  return response;
}

Result<npcs::NpcStateResponse> World::ReadNpc(const npcs::NpcRequest& request) {
  // Read the NPC's state.
  MODLOCK_TRY(world, Entities());
  MODLOCK_TRY(sample, (*world)->ReadNpc(request.npc()));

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

Result<entities::AliveResponse> World::MoveNpc(const npcs::MoveNpcRequest& request) {
  MODLOCK_TRY(world, Entities());
  std::optional<std::array<float, 3>> facing;
  if (request.has_facing()) {
    facing = Floats(request.facing());
  }
  std::optional<std::array<float, 3>> velocity;
  if (request.has_velocity()) {
    velocity = Floats(request.velocity());
  }
  return Alive((*world)->Move(request.npc(), Floats(request.position()), facing, velocity));
}

Result<entities::AliveResponse> World::SetNpcHealth(const npcs::SetNpcHealthRequest& request) {
  MODLOCK_TRY(world, Entities());
  const int32_t max_health = request.has_max_health() ? request.max_health() : request.health();
  return Alive((*world)->SetHealth(request.npc(), request.health(), max_health));
}

Result<entities::AliveResponse> World::RemoveNpc(const npcs::NpcRequest& request) {
  return Alive(RemoveEntity(request.npc()));
}

Result<entities::PickupResponse> World::CreatePickup(const entities::CreatePickupRequest& request) {
  // A pickup reads its aura from its game data entry. The urn's entry shares
  // its designer name; a movement buff names the movement pickup entry.
  const bool urn = request.kind() == entities::PICKUP_KIND_URN;
  gameinterop::WorldEntities::Target target{
      .designer_name = urn ? "citadel_item_pickup_idol" : "citadel_item_pickup",
      .subclass_id = gameinterop::WorldEntities::SubclassId(urn ? "citadel_item_pickup_idol"
                                                                : "movement_powerup_pickup"),
      .team = 0,
      .position = Floats(request.position()),
      .facing = {},
      .velocity = {},
      .health = 0,
      .max_health = 0,
      .lane = std::nullopt,
  };

  // Create the pickup and return it.
  MODLOCK_TRY(entity, CreateEntity(target, {}));
  entities::PickupResponse response;
  response.set_pickup(*entity);
  return response;
}

Result<entities::AliveResponse> World::PickupPresent(const entities::PickupRequest& request) {
  MODLOCK_TRY(world, Entities());
  return Alive((*world)->Exists(request.pickup()));
}

Result<entities::AliveResponse> World::RemovePickup(const entities::PickupRequest& request) {
  return Alive(RemoveEntity(request.pickup()));
}

Result<entities::EntitiesResponse> World::FindEntities(
    const entities::FindEntitiesRequest& request) {
  // Find the entities of the class.
  MODLOCK_TRY(world, Entities());
  MODLOCK_TRY(found, (*world)->Find(request.class_name()));
  entities::EntitiesResponse response;
  response.mutable_entities()->Add(found->begin(), found->end());
  return response;
}

Result<entities::EntitiesResponse> World::FindEntitiesByName(
    const entities::FindEntitiesByNameRequest& request) {
  // Find the entities with the name.
  MODLOCK_TRY(world, Entities());
  MODLOCK_TRY(found, (*world)->FindByName(request.name()));
  entities::EntitiesResponse response;
  response.mutable_entities()->Add(found->begin(), found->end());
  return response;
}

Result<entities::CountResponse> World::RemoveEntities(
    const entities::RemoveEntitiesRequest& request) {
  // Remove the world's entities of the class and count them.
  MODLOCK_TRY(world, Entities());
  MODLOCK_TRY(removed, (*world)->Remove(request.class_name()));
  entities::CountResponse response;
  response.set_count(static_cast<int32_t>(*removed));
  return response;
}

Result<> World::ClearMap() {
  // Kill the map's own units and remove its round objectives; what the mod
  // made stays.
  MODLOCK_TRY(world, Entities());
  MODLOCK_TRY(damage, services_.damage());
  return (*world)->ClearAuthored(**damage);
}

Result<objects::ObjectResponse> World::CreateParticle(const objects::ParticleOptions& request) {
  // Resolve the effects service.
  MODLOCK_TRY(effects, services_.Effects());

  // Describe the particle with its optional tint, data, anchors and parent.
  render::ParticleSettings settings{
      .resource = WithAddon(request.resource()),
      .origin = request.position(),
      .angles = Floats(request.facing()),
      .start_active = !request.inactive(),
  };
  if (request.color() != 0) {
    // The particle takes its color as 0xAABBGGRR.
    settings.tint = render::ParticleTint{.rgba = std::byteswap(request.color()),
                                         .control_point = request.tint_point()};
  }
  if (request.has_point()) {
    settings.data = render::ParticleData{.control_point = request.point().index(),
                                         .value = Floats(request.point().position())};
  }
  for (const auto& anchor : request.anchors()) {
    settings.control_points.emplace_back(anchor.index(), anchor.entity());
  }
  if (request.parent() != 0) {
    settings.parent = request.parent();
  }

  // Create the particle and keep it.
  MODLOCK_TRY(particle, (*effects)->CreateParticle(settings));
  return Keep(std::unique_ptr<render::WorldEffect>(std::move(*particle)));
}

Result<objects::ObjectResponse> World::CreateFog(const objects::FogOptions& request) {
  // kDrawDistance reaches the far edges of the largest map.
  constexpr float kDrawDistance = 16384;
  MODLOCK_TRY(effects, services_.Effects());

  // Create the map's fog controller once.
  if (!fog_) {
    MODLOCK_TRY(controller, (*effects)->CreateFogController(request.position(), kDrawDistance));
    fog_.Hold(std::move(*controller));
  }

  // Create the fog volume with the color's tint.
  const uint32_t color = request.color();
  const std::array<uint8_t, 3> tint{static_cast<uint8_t>(color >> 24),
                                    static_cast<uint8_t>(color >> 16),
                                    static_cast<uint8_t>(color >> 8)};
  MODLOCK_TRY(volume, (*effects)->CreateFogVolume(request.position(), Floats(request.facing()),
                                                  Floats(request.mins()), Floats(request.maxs()),
                                                  request.strength(), tint));
  return Keep(std::move(*volume));
}

Result<> World::MoveEntity(const entities::MoveEntityRequest& request) {
  std::optional<Vector> position;
  if (request.has_position()) {
    position = Floats(request.position());
  }
  std::optional<Vector> facing;
  if (request.has_facing()) {
    facing = Floats(request.facing());
  }
  std::optional<Vector> velocity;
  if (request.has_velocity()) {
    velocity = Floats(request.velocity());
  }
  if (auto found = placed_.Find(request.entity())) {
    auto* thing = *found;
    if (thing->kind == PlacedThing::Kind::kUnit) {
      MODLOCK_TRY(world, Entities());
      MODLOCK_TRY(alive, (*world)->Move(request.entity(), position, facing, velocity));
      if (!*alive) {
        return std::unexpected("no live entity has that handle");
      }
      return {};
    }
    if (!std::holds_alternative<std::monostate>(thing->body)) {
      std::optional<uint32_t> live_handle;
      if (auto* effect = std::get_if<std::unique_ptr<render::WorldEffect>>(&thing->body)) {
        std::optional<geometry::Vec3> origin;
        if (request.has_position()) {
          origin = request.position();
        }
        (*effect)->Move(origin, facing);
        live_handle = (*effect)->Handle();
      } else if (auto* text = std::get_if<std::unique_ptr<render::WorldTextEntity>>(&thing->body)) {
        std::optional<geometry::Vec3> origin;
        if (request.has_position()) {
          origin = request.position();
        }
        std::optional<geometry::EulerAngles> angles;
        if (request.has_facing()) {
          angles = request.facing();
        }
        (*text)->SetOrigin(origin, angles);
        live_handle = (*text)->Handle();
      }
      if (!live_handle) {
        return std::unexpected("no live entity has that handle");
      }
      if (velocity) {
        MODLOCK_TRY(system, services_.EntitySystem());
        void* const live = gameinterop::EntityInstance(*system, *live_handle);
        if (!live) {
          return std::unexpected("no live entity has that handle");
        }
        gameinterop::TeleportEntity(live, nullptr, nullptr, velocity->data());
      }
      return {};
    }
  }
  MODLOCK_TRY(system, services_.EntitySystem());
  void* const live = gameinterop::EntityInstance(*system, request.entity());
  if (!live) {
    return std::unexpected("no live entity has that handle");
  }
  gameinterop::TeleportEntity(live, position ? position->data() : nullptr,
                              facing ? facing->data() : nullptr,
                              velocity ? velocity->data() : nullptr);
  return {};
}

Result<> World::MoveEntity(uint32_t entity, const std::optional<Vector>& position,
                           const std::optional<Vector>& facing,
                           const std::optional<Vector>& velocity) {
  MODLOCK_TRY(live, LiveEntity(entity));
  gameinterop::TeleportEntity(*live, position ? position->data() : nullptr,
                              facing ? facing->data() : nullptr,
                              velocity ? velocity->data() : nullptr);
  return {};
}

Result<> World::PushEntity(const entities::PushEntityRequest& request) {
  // Add the motion through the engine's impulse calls.
  MODLOCK_TRY(dynamics, services_.dynamics());
  MODLOCK_TRY(entity, LiveEntity(request.entity()));
  const auto velocity = Floats(request.velocity());
  (*dynamics)->push(*entity, velocity.data());
  if (request.has_spin()) {
    const auto spin = Floats(request.spin());
    (*dynamics)->spin(*entity, spin.data());
  }
  return {};
}

Result<objects::ObjectResponse> World::Keep(PlacedThing::Body object) {
  MODLOCK_TRY(handle, placed_.AddObject(std::move(object)));
  objects::ObjectResponse response;
  response.set_object(*handle);
  return response;
}

}  // namespace modlock::wasm
