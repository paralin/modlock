#include "wasm/world/world.h"

#include <algorithm>
#include <array>
#include <cctype>
#include <chrono>
#include <deque>
#include <optional>
#include <string_view>
#include <utility>
#include <vector>

#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/keyvalues.h"
#include "try.h"
#include "wasm/core/services.h"
#include "wasm/core/text_values.h"
#include "wasm/core/values.h"
#include "wasm/world/entity_fields.h"
#include "wasm/world/entity_rules.h"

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
    if (auto refused = RefuseKeyValue(pair.key()); !refused.empty()) {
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
    MODLOCK_TRY(calls, services_.entity_calls());
    entities_.emplace(**calls);
  }
  return &*entities_;
}

void World::Frame() {
  // The transmit pass withholds by entity index alone, so a gone entity's
  // audience would otherwise apply to the next entity at its index.
  if (entities_) {
    visibility_.Prune([this](uint32_t entity) {
      auto live = entities_->Exists(entity);
      return live && !*live;
    });
  }
  if (auto* effects = services_.effects.Loaded()) {
    (*effects)->Sweep(std::chrono::steady_clock::now());
  }

  // Finish the entities spawned this frame together.
  if (spawned_ && entities_) {
    entities_->FinishSpawns();
  }
  spawned_ = false;
}

void World::WorldEnding() {
  // Remove the world's objects and forget its entities, then the effects the
  // engine freed with it.
  RemoveWorld();
  entities_.reset();
  scaled_.clear();
  if (auto* effects = services_.effects.Loaded()) {
    (*effects)->InvalidateAfterEngineReset();
  }
  spawned_ = false;
}

void World::Leave(int32_t slot) {
  visibility_.Leave(slot);
}

void World::Clear() {
  // Remove the world's objects and put back the scale of each entity the mod
  // rescaled. A handle whose entity is gone no longer resolves, so a reused
  // index keeps its own scale.
  RemoveWorld();
  if (entities_) {
    for (const auto& [entity, scale] : scaled_) {
      static_cast<void>(entities_->FireInput(entity, "SetAbsScale", gameinterop::EntityValue{scale},
                                             std::nullopt));
    }
  }
  scaled_.clear();
}

void World::Withhold(gameinterop::TransmitSet& set, const Sight&) {
  // A text object's entity changes with its words, so each update reads the
  // current handles. Without a loaded world nothing hangs below them.
  visibility_.Withhold(
      set, [this](uint32_t id) { return ObjectHandle(id); },
      [this](uint32_t handle, auto visit) {
        if (entities_) {
          entities_->ForEachDescendant(handle, visit);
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
  MODLOCK_TRY(object, FindObject(request.object()));
  if (auto* model = std::get_if<std::unique_ptr<render::WorldEffect>>(*object)) {
    std::optional<std::array<float, 3>> angles;
    if (request.has_facing()) {
      angles = Floats(request.facing());
    }
    (*model)->Move(request.position(), angles);
  } else {
    std::get<std::unique_ptr<render::WorldTextEntity>>(**object)->SetOrigin(request.position(),
                                                                            request.facing());
  }
  return {};
}

Result<> World::SetText(const objects::SetTextRequest& request) {
  // Find the object and check it is text.
  MODLOCK_TRY(object, FindObject(request.object()));
  auto* text = std::get_if<std::unique_ptr<render::WorldTextEntity>>(*object);
  if (text == nullptr) {
    return std::unexpected("the object is not text");
  }

  // Replace the words.
  (*text)->SetMessage(request.text());
  return {};
}

Result<> World::SetObjectHidden(const objects::SetObjectHiddenRequest& request) {
  // Showing the object again drops it from the player's hidden set.
  MODLOCK_CHECK(FindObject(request.object()));
  if (!request.hidden()) {
    visibility_.Unhide(request.player(), request.object());
    return {};
  }

  // The engine sends only what its transmit pass allows, so hiding needs the
  // shared transmit hook.
  MODLOCK_CHECK(sight_.Transmit());
  visibility_.Hide(request.player(), request.object());
  return {};
}

Result<> World::RemoveObject(const objects::ObjectRequest& request) {
  // Find the object.
  MODLOCK_TRY(object, FindObject(request.object()));

  // Forget who may see it, then remove it from the world.
  visibility_.RemoveObject(request.object(), ObjectHandle(request.object()));
  std::visit([](auto& handle) { handle->Remove(); }, **object);
  objects_.erase(request.object());
  return {};
}

Result<> World::ShowObjectOnlyTo(const objects::ShowObjectOnlyToRequest& request) {
  // Find the object.
  MODLOCK_CHECK(FindObject(request.object()));

  // Collect the audience's slot bits.
  MODLOCK_TRY(slots, Visibility::Audience(request.players()));

  // The engine sends only what its transmit pass allows, so an audience
  // needs the shared transmit hook.
  MODLOCK_CHECK(sight_.Transmit());
  visibility_.ShowObjectOnlyTo(request.object(), *slots);
  return {};
}

Result<> World::ShowObjectToAll(const objects::ObjectRequest& request) {
  MODLOCK_CHECK(FindObject(request.object()));
  visibility_.ShowObjectToAll(request.object());
  return {};
}

Result<entities::EntityResponse> World::ObjectEntity(const objects::ObjectRequest& request) {
  // Find the object and check it is a model or particle.
  MODLOCK_TRY(object, FindObject(request.object()));
  auto* effect = std::get_if<std::unique_ptr<render::WorldEffect>>(*object);
  if (effect == nullptr) {
    return std::unexpected("the object is text, which has no entity");
  }

  // Answer its live entity.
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

  // Create the bot and remember its slot, so Clear can remove it.
  MODLOCK_TRY(
      slot, (*bots)->creation.Create(request.name().c_str(), request.team(),
                                     static_cast<uint32_t>(hero->id), Floats(request.position())));
  bots_.insert(*slot);
  players::BotResponse response;
  response.set_player(*slot);
  return response;
}

Result<> World::RemoveBot(const players::PlayerRequest& request) {
  // Find the bot the mod added in that slot.
  auto found = bots_.find(request.player());
  if (found == bots_.end()) {
    return std::unexpected("the mod added no bot in that slot");
  }

  // Disconnect the bot's slot.
  MODLOCK_TRY(server, services_.server());
  if (!(*server)->DisconnectClient(*found, gameinterop::kDisconnectKicked, "removed by its mod")) {
    return std::unexpected("the server cannot disconnect clients");
  }
  Depart(*found);
  bots_.erase(found);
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
                               write.value(), addon_));
    }
    return {};
  };
}

Result<entities::EntityResponse> World::CreateEntity(const entities::EntityOptions& request) {
  // Refuse a class that runs console lines, then resolve the world and the
  // requested key values.
  if (auto refused = RefuseEntityClass(request.designer_name()); !refused.empty()) {
    return std::unexpected(std::move(refused));
  }
  MODLOCK_TRY(world, Entities());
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

  // Create the entity, sent to every client when asked.
  MODLOCK_TRY(entity,
              (*world)->CreateEntity(target, *key_values, WriteBeforeSpawn(request.fields())));
  if (request.transmit_always()) {
    auto sent = (*world)->TransmitAlways(*entity);
    if (!sent || !*sent) {
      (void)(*world)->RemoveEntity(*entity);
      return std::unexpected(sent ? request.designer_name() + " did not survive its spawn"
                                  : sent.error());
    }
  }

  // Remember the entity as the mod's own and return it.
  created_.insert(*entity);
  entities::EntityResponse response;
  response.set_entity(*entity);
  return response;
}

Result<entities::AliveResponse> World::FireInput(const entities::FireInputRequest& request) {
  // Refuse an input that rewires an entity or runs a script, and any input to
  // a live entity whose class runs console lines, such as one a map placed.
  // An entity that is gone is left to the world, which reports it so.
  if (auto refused = RefuseInput(request.input()); !refused.empty()) {
    return std::unexpected(std::move(refused));
  }
  if (auto target = LiveEntity(request.entity())) {
    if (auto refused = RefuseEntityClass(gameinterop::DesignerName(*target)); !refused.empty()) {
      return std::unexpected(std::move(refused));
    }
  }

  // Fire the input on the entity, from its activator when given.
  MODLOCK_TRY(world, Entities());
  std::optional<uint32_t> activator;
  if (request.has_activator()) {
    activator = request.activator();
  }

  // The first rescale of an entity the mod did not create records the scale
  // it had, which Clear puts back. Source matches input names in any case.
  if (!created_.contains(request.entity()) && !scaled_.contains(request.entity()) &&
      EqualsInput(request.input(), "SetAbsScale")) {
    fields::ReadFieldRequest read;
    read.set_entity(request.entity());
    read.set_class_name("CGameSceneNode");
    read.set_field("m_flScale");
    read.set_type(fields::FIELD_TYPE_FLOAT32);
    if (auto scale = ReadEntityField(services_, read);
        scale && scale->value().value_case() == fields::FieldValue::kNumber) {
      scaled_[request.entity()] = static_cast<float>(scale->value().number());
    }
  }
  return Alive(
      (*world)->FireInput(request.entity(), request.input(), Value(request.value()), activator));
}

Result<entities::AliveResponse> World::RemoveEntity(const entities::EntityRequest& request) {
  // Resolve the world.
  MODLOCK_TRY(world, Entities());

  // Only the mod's own entities are removed, so a stale or mistaken handle
  // cannot take a player or the map's entities out of the world.
  if (!created_.erase(request.entity())) {
    return std::unexpected("the mod did not create the entity");
  }
  visibility_.ShowEntityToAll(request.entity());
  return Alive((*world)->RemoveEntity(request.entity()));
}

Result<> World::ShowEntityOnlyTo(const entities::ShowEntityOnlyToRequest& request) {
  // Only the mod's own entities take an audience, so a mod cannot keep a
  // player's hero or the map's entities from a client.
  if (!created_.contains(request.entity())) {
    return std::unexpected("the mod did not create the entity");
  }
  MODLOCK_TRY(slots, Visibility::Audience(request.players()));

  // The engine sends only what its transmit pass allows, so an audience
  // needs the shared transmit hook.
  MODLOCK_CHECK(sight_.Transmit());
  visibility_.ShowEntityOnlyTo(request.entity(), *slots);
  return {};
}

Result<> World::ShowEntityToAll(const entities::EntityRequest& request) {
  if (!created_.contains(request.entity())) {
    return std::unexpected("the mod did not create the entity");
  }
  visibility_.ShowEntityToAll(request.entity());
  return {};
}

Result<World::Object*> World::FindObject(uint32_t id) {
  const auto found = objects_.find(id);
  if (found == objects_.end()) {
    return std::unexpected("no object has that identifier");
  }
  return &found->second;
}

std::optional<uint32_t> World::ObjectHandle(uint32_t id) const {
  const auto found = objects_.find(id);
  if (found == objects_.end()) {
    return std::nullopt;
  }
  return std::visit([](const auto& object) { return object->Handle(); }, found->second);
}

Result<npcs::NpcResponse> World::SpawnNpc(const npcs::NpcOptions& request) {
  // Refuse a class that runs console lines, then resolve the world.
  if (auto refused = RefuseEntityClass(request.class_name()); !refused.empty()) {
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

  // Spawn the NPC and remember it as the mod's own.
  MODLOCK_TRY(entity, (*world)->Spawn(target, WriteBeforeSpawn(request.fields())));
  created_.insert(*entity);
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
  entities::EntityRequest entity;
  entity.set_entity(request.npc());
  return RemoveEntity(entity);
}

Result<entities::PickupResponse> World::CreatePickup(const entities::CreatePickupRequest& request) {
  // Resolve the world.
  MODLOCK_TRY(world, Entities());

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

  // Create the pickup and remember it as the mod's own.
  MODLOCK_TRY(entity, (*world)->CreateEntity(target, {}));
  created_.insert(*entity);
  entities::PickupResponse response;
  response.set_pickup(*entity);
  return response;
}

Result<entities::AliveResponse> World::PickupPresent(const entities::PickupRequest& request) {
  MODLOCK_TRY(world, Entities());
  return Alive((*world)->Exists(request.pickup()));
}

Result<entities::AliveResponse> World::RemovePickup(const entities::PickupRequest& request) {
  entities::EntityRequest entity;
  entity.set_entity(request.pickup());
  return RemoveEntity(entity);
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
    fog_ = std::move(*controller);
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
  // Move the entity, keeping each part of its pose unless given.
  MODLOCK_TRY(entity, LiveEntity(request.entity()));
  const auto position = Floats(request.position());
  const auto facing = Floats(request.facing());
  const auto velocity = Floats(request.velocity());
  gameinterop::TeleportEntity(*entity, request.has_position() ? position.data() : nullptr,
                              request.has_facing() ? facing.data() : nullptr,
                              request.has_velocity() ? velocity.data() : nullptr);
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

void World::RemoveWorld() {
  // Remove the text, effect and fog objects.
  for (auto& [id, object] : objects_) {
    std::visit([](auto& handle) { handle->Remove(); }, object);
  }
  objects_.clear();
  if (fog_) {
    fog_->Remove();
    fog_.reset();
  }

  // Remove the entities the mod created.
  if (entities_) {
    for (const auto entity : created_) {
      static_cast<void>(entities_->RemoveEntity(entity));
    }
  }
  created_.clear();
  visibility_.Clear();

  // Only the engine removes a bot's connection.
  if (auto server = services_.server()) {
    for (const auto slot : bots_) {
      if ((*server)->DisconnectClient(slot, gameinterop::kDisconnectKicked, "removed by its mod")) {
        Depart(slot);
      }
    }
  }
  bots_.clear();
}

void World::Depart(int32_t slot) {
  departing_[slot] = gameinterop::ConnectionTracker::StateForSlot(slot).generation;
}

bool World::Departing() {
  std::erase_if(departing_, [](const auto& entry) {
    const auto state = gameinterop::ConnectionTracker::StateForSlot(entry.first);
    return !state.occupied || state.generation != entry.second;
  });
  return !departing_.empty();
}

objects::ObjectResponse World::Keep(Object object) {
  // Store the object under the next id and return the id.
  const auto id = next_object_++;
  objects_.emplace(id, std::move(object));
  objects::ObjectResponse response;
  response.set_object(id);
  return response;
}

}  // namespace modlock::wasm
