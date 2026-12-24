//go:build deps_only

#include "wasm/world.h"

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
#include "wasm/entity_fields.h"
#include "wasm/entity_rules.h"
#include "wasm/game.h"
#include "wasm/game_internal.h"
#include "wasm/text_values.h"

namespace modlock::wasm {

namespace {

// kNotCreated refuses a call that only the mod's own entities take, and
// kNotLive a move of an entity that is gone.
constexpr char kNotCreated[] = "the mod did not create the entity";
constexpr char kNotLive[] = "no live entity has that handle";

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
std::expected<std::vector<gameinterop::EntityKeyValue>, std::string> KeyValues(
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
std::expected<entities::AliveResponse, std::string> Alive(std::expected<bool, std::string> alive) {
  if (!alive) {
    return std::unexpected(alive.error());
  }
  entities::AliveResponse response;
  response.set_alive(*alive);
  return response;
}

}  // namespace

World::World(GameServices& services, EngineHost* engine) : services_(services), engine_(engine) {
  services_.TransmitSources().Add(this);
}

World::~World() {
  services_.TransmitSources().Remove(this);
}

std::expected<gameinterop::WorldEntities*, std::string> World::Entities() {
  if (!entities_) {
    // Build the world's entities on the host's resolved calls.
    auto calls = services_.EntityCalls();
    if (!calls) {
      return std::unexpected(calls.error());
    }
    entities_.emplace(**calls);
  }
  return &*entities_;
}

void World::Frame() {
  // The transmit pass withholds by entity index alone, so a gone entity's
  // limits would otherwise apply to the next entity at its index. A text
  // keeps its own, since SetText builds a gone one again.
  if (!visibility_.Empty()) {
    if (const auto system = services_.EntitySystem()) {
      visibility_.Prune(
          [&](uint32_t handle) { return !gameinterop::EntityInstance(*system, handle); },
          [this](uint32_t handle) {
            const auto found = placed_.find(handle);
            return found != placed_.end() && std::holds_alternative<Label>(found->second);
          });
    }
  }
  services_.SweepEffects(std::chrono::steady_clock::now());

  // Finish the entities spawned this frame together.
  if (spawned_ && entities_) {
    entities_->FinishSpawns();
  }
  spawned_ = false;
}

void World::WorldEnding() {
  // Remove what the mod placed and forget the world's entities, then the effects the
  // engine freed with it.
  RemoveWorld();
  entities_.reset();
  scaled_.clear();
  services_.InvalidateEffects();
  spawned_ = false;
}

void World::Leave(int32_t slot) {
  visibility_.Leave(slot);
}

void World::Clear() {
  // Remove what the mod placed and put back the scale of each entity the mod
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

void World::Withhold(gameinterop::TransmitSet& set, const Sources<CameraSource>& /*cameras*/) {
  // Without a loaded world nothing hangs below an entity.
  visibility_.Withhold(set, [this](uint32_t handle, auto visit) {
    if (entities_) {
      entities_->ForEachDescendant(handle, visit);
    }
  });
}

std::string World::WithAddon(std::string text) const {
  return wasm::WithAddon(std::move(text), addon_);
}

std::expected<objects::ObjectResponse, std::string> World::CreateModel(
    const objects::ModelOptions& request) {
  // Resolve the effect factory.
  auto effects = services_.Effects();
  if (!effects) {
    return std::unexpected(effects.error());
  }

  // Create the model and keep it as the mod's own.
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
  auto model = (*effects)->CreateModel(settings);
  if (!model) {
    return std::unexpected(model.error());
  }
  return Keep(std::move(*model));
}

std::expected<objects::ObjectResponse, std::string> World::CreateText(
    const objects::TextOptions& request) {
  // Resolve the text factory.
  auto text = services_.Text();
  if (!text) {
    return std::unexpected(text.error());
  }

  // Create the text and keep it as the mod's own.
  render::WorldTextStyle style{
      .font_size = request.font_size() == 0 ? 100 : request.font_size(),
      // The entity takes its color as 0xAABBGGRR.
      .color_abgr = request.color() == 0 ? UINT32_MAX : std::byteswap(request.color()),
      .face_camera = request.face_camera(),
      .scale = request.scale() == 0 ? 1 : request.scale(),
      .justify_horizontal = static_cast<std::uint32_t>(request.align()),
      .justify_vertical = static_cast<std::uint32_t>(request.vertical_align()),
  };
  auto entity = (*text)->Create(request.text(), request.position(), request.facing(), style);
  if (!entity) {
    return std::unexpected(entity.error());
  }
  return Keep(std::move(*entity));
}

std::expected<void, std::string> World::MoveObject(const objects::MoveObjectRequest& request) {
  // Find the object.
  const auto object = Object(request.object());
  if (!object) {
    return std::unexpected(object.error());
  }

  // This call turns a text to zero angles when the request has none; every
  // other object keeps its own.
  Pose pose{.position = request.position(), .facing = {}, .velocity = {}};
  if (request.has_facing() || std::holds_alternative<Label>(**object)) {
    pose.facing = request.facing();
  }

  // An object that is gone stays gone, which this call does not report.
  if (auto moved = Move(request.object(), pose); !moved) {
    return std::unexpected(moved.error());
  }
  return {};
}

std::expected<void, std::string> World::SetText(const objects::SetTextRequest& request) {
  // Find the object and check it is text.
  const auto object = Object(request.object());
  if (!object) {
    return std::unexpected(object.error());
  }
  auto* label = std::get_if<Label>(*object);
  if (label == nullptr) {
    return std::unexpected("the object is not text");
  }

  // Replace the words. A text that refuses new ones, or is gone, is built
  // again as a new entity, which takes over its limits.
  const auto before = (*label)->Handle();
  (*label)->SetMessage(request.text());
  if (const auto after = (*label)->Handle(); after && after != before) {
    visibility_.Replace(request.object(), *after);
  }
  return {};
}

std::expected<void, std::string> World::SetObjectHidden(
    const objects::SetObjectHiddenRequest& request) {
  if (auto object = Object(request.object()); !object) {
    return std::unexpected(object.error());
  }
  return SetHidden(request.object(), request.player(), request.hidden());
}

std::expected<void, std::string> World::RemoveObject(const objects::ObjectRequest& request) {
  if (auto object = Object(request.object()); !object) {
    return std::unexpected(object.error());
  }
  if (auto removed = Remove(request.object()); !removed) {
    return std::unexpected(removed.error());
  }
  return {};
}

std::expected<void, std::string> World::ShowObjectOnlyTo(
    const objects::ShowObjectOnlyToRequest& request) {
  if (auto object = Object(request.object()); !object) {
    return std::unexpected(object.error());
  }
  return ShowOnlyTo(request.object(), request.players());
}

std::expected<void, std::string> World::ShowObjectToAll(const objects::ObjectRequest& request) {
  if (auto object = Object(request.object()); !object) {
    return std::unexpected(object.error());
  }
  visibility_.ShowToAll(request.object());
  return {};
}

std::expected<entities::EntityResponse, std::string> World::ObjectEntity(
    const objects::ObjectRequest& request) {
  // Find the object and check it is a model, particle or fog box.
  const auto object = Object(request.object());
  if (!object) {
    return std::unexpected(object.error());
  }
  const auto* effect = std::get_if<Effect>(*object);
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

std::expected<players::BotResponse, std::string> World::AddBot(const players::BotOptions& request) {
  // Resolve the hero and the bot service.
  auto heroes = services_.Heroes();
  if (!heroes) {
    return std::unexpected(heroes.error());
  }
  auto hero = FindHero(**heroes, request);
  if (!hero) {
    return std::unexpected(hero.error());
  }
  auto bots = services_.Bots();
  if (!bots) {
    return std::unexpected(bots.error());
  }

  // Create the bot and remember its slot, so Clear can remove it.
  auto slot = (*bots)->Create(request.name().c_str(), request.team(),
                              static_cast<uint32_t>(hero->id), Floats(request.position()));
  if (!slot) {
    return std::unexpected(slot.error());
  }
  bots_.insert(*slot);
  players::BotResponse response;
  response.set_player(*slot);
  return response;
}

std::expected<void, std::string> World::RemoveBot(const players::PlayerRequest& request) {
  // Find the bot the mod added in that slot.
  auto found = bots_.find(request.player());
  if (found == bots_.end()) {
    return std::unexpected("the mod added no bot in that slot");
  }

  // Disconnect the bot's slot.
  auto server = services_.Server();
  if (!server) {
    return std::unexpected(server.error());
  }
  if (!(*server)->DisconnectClient(*found, gameinterop::kDisconnectKicked, "removed by its mod")) {
    return std::unexpected("the server cannot disconnect clients");
  }
  Depart(*found);
  bots_.erase(found);
  return {};
}

std::expected<void, std::string> World::Precache(const PrecacheOptions& request) {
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
  return [this, &fields](void* created) -> std::expected<void, std::string> {
    for (const auto& write : fields) {
      auto stored = StoreField(services_, created, write.class_name(), write.field(), write.type(),
                               write.value(), addon_);
      if (!stored) {
        return stored;
      }
    }
    return {};
  };
}

std::expected<entities::EntityResponse, std::string> World::CreateEntity(
    const entities::EntityOptions& request) {
  // Refuse a class that runs console lines, then resolve the world and the
  // requested key values.
  if (auto refused = RefuseEntityClass(request.designer_name()); !refused.empty()) {
    return std::unexpected(std::move(refused));
  }
  auto world = Entities();
  if (!world) {
    return std::unexpected(world.error());
  }
  std::deque<std::string> filled;
  auto key_values = KeyValues(request.key_values(), *this, filled);
  if (!key_values) {
    return std::unexpected(key_values.error());
  }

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
  auto entity = (*world)->CreateEntity(target, *key_values, WriteBeforeSpawn(request.fields()));
  if (!entity) {
    return std::unexpected(entity.error());
  }
  if (request.transmit_always()) {
    auto sent = (*world)->TransmitAlways(*entity);
    if (!sent || !*sent) {
      (void)(*world)->RemoveEntity(*entity);
      return std::unexpected(sent ? request.designer_name() + " did not survive its spawn"
                                  : sent.error());
    }
  }

  // Remember the entity as the mod's own and return it.
  placed_.insert_or_assign(*entity, Plain{});
  entities::EntityResponse response;
  response.set_entity(*entity);
  return response;
}

std::expected<entities::AliveResponse, std::string> World::FireInput(
    const entities::FireInputRequest& request) {
  // Refuse an input that rewires an entity or runs a script, and any input to
  // a live entity whose class runs console lines, such as one a map placed.
  // An entity that is gone is left to the world, which reports it so.
  if (auto refused = RefuseInput(request.input()); !refused.empty()) {
    return std::unexpected(std::move(refused));
  }
  if (auto target = LiveEntity(services_.EntitySystem(), request.entity())) {
    if (auto refused = RefuseEntityClass(gameinterop::DesignerName(*target)); !refused.empty()) {
      return std::unexpected(std::move(refused));
    }
  }

  // Fire the input on the entity, from its activator when given.
  auto world = Entities();
  if (!world) {
    return std::unexpected(world.error());
  }
  std::optional<uint32_t> activator;
  if (request.has_activator()) {
    activator = request.activator();
  }

  // The first rescale of an entity the mod did not create records the scale
  // it had, which Clear puts back. Source matches input names in any case.
  if (!placed_.contains(request.entity()) && !scaled_.contains(request.entity()) &&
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

std::expected<entities::AliveResponse, std::string> World::RemoveEntity(
    const entities::EntityRequest& request) {
  return Alive(Remove(request.entity()));
}

std::expected<void, std::string> World::SetEntityHidden(
    const entities::SetEntityHiddenRequest& request) {
  return SetHidden(request.entity(), request.player(), request.hidden());
}

std::expected<void, std::string> World::ShowEntityOnlyTo(
    const entities::ShowEntityOnlyToRequest& request) {
  return ShowOnlyTo(request.entity(), request.players());
}

std::expected<void, std::string> World::ShowEntityToAll(const entities::EntityRequest& request) {
  if (!placed_.contains(request.entity())) {
    return std::unexpected(kNotCreated);
  }
  visibility_.ShowToAll(request.entity());
  return {};
}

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
  return Alive(MoveUnit(request.npc(), pose));
}

std::expected<entities::AliveResponse, std::string> World::SetNpcHealth(
    const npcs::SetNpcHealthRequest& request) {
  auto world = Entities();
  if (!world) {
    return std::unexpected(world.error());
  }
  const int32_t max_health = request.has_max_health() ? request.max_health() : request.health();
  return Alive((*world)->SetHealth(request.npc(), request.health(), max_health));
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
  auto world = Entities();
  if (!world) {
    return std::unexpected(world.error());
  }
  return Alive((*world)->Exists(request.pickup()));
}

std::expected<entities::AliveResponse, std::string> World::RemovePickup(
    const entities::PickupRequest& request) {
  return Alive(Remove(request.pickup()));
}

std::expected<entities::EntitiesResponse, std::string> World::FindEntities(
    const entities::FindEntitiesRequest& request) {
  // Find the entities of the class.
  auto world = Entities();
  if (!world) {
    return std::unexpected(world.error());
  }
  auto found = (*world)->Find(request.class_name());
  if (!found) {
    return std::unexpected(found.error());
  }
  entities::EntitiesResponse response;
  response.mutable_entities()->Add(found->begin(), found->end());
  return response;
}

std::expected<entities::EntitiesResponse, std::string> World::FindEntitiesByName(
    const entities::FindEntitiesByNameRequest& request) {
  // Find the entities with the name.
  auto world = Entities();
  if (!world) {
    return std::unexpected(world.error());
  }
  auto found = (*world)->FindByName(request.name());
  if (!found) {
    return std::unexpected(found.error());
  }
  entities::EntitiesResponse response;
  response.mutable_entities()->Add(found->begin(), found->end());
  return response;
}

std::expected<entities::CountResponse, std::string> World::RemoveEntities(
    const entities::RemoveEntitiesRequest& request) {
  // Remove the world's entities of the class and count them.
  auto world = Entities();
  if (!world) {
    return std::unexpected(world.error());
  }
  auto removed = (*world)->Remove(request.class_name());
  if (!removed) {
    return std::unexpected(removed.error());
  }
  entities::CountResponse response;
  response.set_count(static_cast<int32_t>(*removed));
  return response;
}

std::expected<void, std::string> World::ClearMap() {
  // Kill the map's own units and remove its round objectives; what the mod
  // made stays.
  auto world = Entities();
  if (!world) {
    return std::unexpected(world.error());
  }
  auto damage = services_.Damage();
  if (!damage) {
    return std::unexpected(damage.error());
  }
  return (*world)->ClearAuthored(**damage);
}

std::expected<objects::ObjectResponse, std::string> World::CreateParticle(
    const objects::ParticleOptions& request) {
  // Resolve the effects service.
  auto effects = services_.Effects();
  if (!effects) {
    return std::unexpected(effects.error());
  }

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
  auto particle = (*effects)->CreateParticle(settings);
  if (!particle) {
    return std::unexpected(particle.error());
  }
  return Keep(Effect(std::move(*particle)));
}

std::expected<objects::ObjectResponse, std::string> World::CreateFog(
    const objects::FogOptions& request) {
  // kDrawDistance reaches the far edges of the largest map.
  constexpr float kDrawDistance = 16384;
  auto effects = services_.Effects();
  if (!effects) {
    return std::unexpected(effects.error());
  }

  // Create the map's fog controller once.
  if (!fog_) {
    auto controller = (*effects)->CreateFogController(request.position(), kDrawDistance);
    if (!controller) {
      return std::unexpected(controller.error());
    }
    fog_ = std::move(*controller);
  }

  // Create the fog volume with the color's tint.
  const uint32_t color = request.color();
  const std::array<uint8_t, 3> tint{static_cast<uint8_t>(color >> 24),
                                    static_cast<uint8_t>(color >> 16),
                                    static_cast<uint8_t>(color >> 8)};
  auto volume = (*effects)->CreateFogVolume(request.position(), Floats(request.facing()),
                                            Floats(request.mins()), Floats(request.maxs()),
                                            request.strength(), tint);
  if (!volume) {
    return std::unexpected(volume.error());
  }
  return Keep(std::move(*volume));
}

std::expected<void, std::string> World::MoveEntity(const entities::MoveEntityRequest& request) {
  // Move the entity, keeping each part of its pose unless given.
  Pose pose;
  if (request.has_position()) {
    pose.position = request.position();
  }
  if (request.has_facing()) {
    pose.facing = request.facing();
  }
  if (request.has_velocity()) {
    pose.velocity = Floats(request.velocity());
  }
  const auto moved = Move(request.entity(), pose);
  if (!moved) {
    return std::unexpected(moved.error());
  }
  if (!*moved) {
    return std::unexpected(kNotLive);
  }
  return {};
}

std::expected<void, std::string> World::PushEntity(const entities::PushEntityRequest& request) {
  // Add the motion through the engine's impulse calls.
  auto dynamics = services_.Dynamics();
  if (!dynamics) {
    return std::unexpected(dynamics.error());
  }
  auto entity = LiveEntity(services_.EntitySystem(), request.entity());
  if (!entity) {
    return std::unexpected(entity.error());
  }
  const auto velocity = Floats(request.velocity());
  (*dynamics)->push(*entity, velocity.data());
  if (request.has_spin()) {
    const auto spin = Floats(request.spin());
    (*dynamics)->spin(*entity, spin.data());
  }
  return {};
}

void World::RemoveWorld() {
  // Remove the entities the mod created, then the fog controller its fog
  // boxes needed.
  for (auto& [handle, placed] : placed_) {
    static_cast<void>(Discard(handle, placed));
  }
  placed_.clear();
  visibility_.Clear();
  if (fog_) {
    fog_->Remove();
    fog_.reset();
  }

  // Only the engine removes a bot's connection.
  if (auto server = services_.Server()) {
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

template <typename Wrapper>
std::expected<objects::ObjectResponse, std::string> World::Keep(std::unique_ptr<Wrapper> object) {
  // The mod names the object by the handle its entity has now.
  const auto handle = object->Handle();
  if (!handle) {
    return std::unexpected("the object did not survive its spawn");
  }
  placed_.insert_or_assign(*handle, std::move(object));
  objects::ObjectResponse response;
  response.set_object(*handle);
  return response;
}

std::expected<World::Placed*, std::string> World::Object(uint32_t handle) {
  const auto found = placed_.find(handle);
  if (found == placed_.end() || std::holds_alternative<Plain>(found->second) ||
      std::holds_alternative<Unit>(found->second)) {
    return std::unexpected("no object has that identifier");
  }
  return &found->second;
}

std::expected<bool, std::string> World::Move(uint32_t handle, const Pose& pose) {
  // The world moves a unit, and the engine's teleport any entity without a
  // wrapper, including one the mod did not create.
  const auto found = placed_.find(handle);
  if (found != placed_.end() && std::holds_alternative<Unit>(found->second)) {
    return MoveUnit(handle, pose);
  }
  const auto position = Floats(pose.position.value_or(geometry::Vec3()));
  const auto facing = Floats(pose.facing.value_or(geometry::EulerAngles()));
  const auto system = services_.EntitySystem();
  if (found == placed_.end() || std::holds_alternative<Plain>(found->second)) {
    auto entity = LiveEntity(system, handle);
    if (!entity) {
      return std::unexpected(entity.error());
    }
    gameinterop::TeleportEntity(*entity, pose.position ? position.data() : nullptr,
                                pose.facing ? facing.data() : nullptr,
                                pose.velocity ? pose.velocity->data() : nullptr);
    return true;
  }

  // A wrapper places its own entity, and keeps the pose it was given.
  std::optional<uint32_t> live;
  if (auto* effect = std::get_if<Effect>(&found->second)) {
    (*effect)->Move(pose.position, pose.facing ? std::optional(facing) : std::nullopt);
    live = (*effect)->Handle();
  } else {
    auto& label = std::get<Label>(found->second);
    label->SetOrigin(pose.position, pose.facing);
    live = label->Handle();
  }
  if (!live) {
    return false;
  }

  // Neither wrapper takes a velocity.
  if (pose.velocity) {
    auto entity = LiveEntity(system, *live);
    if (!entity) {
      return std::unexpected(entity.error());
    }
    gameinterop::TeleportEntity(*entity, nullptr, nullptr, pose.velocity->data());
  }
  return true;
}

std::expected<bool, std::string> World::MoveUnit(uint32_t handle, const Pose& pose) {
  auto world = Entities();
  if (!world) {
    return std::unexpected(world.error());
  }
  std::optional<std::array<float, 3>> position;
  if (pose.position) {
    position = Floats(*pose.position);
  }
  std::optional<std::array<float, 3>> facing;
  if (pose.facing) {
    facing = Floats(*pose.facing);
  }
  return (*world)->Move(handle, position, facing, pose.velocity);
}

std::expected<bool, std::string> World::Remove(uint32_t handle) {
  // Only the mod's own entities are removed, so a stale or mistaken handle
  // cannot take a player or the map's entities out of the world.
  auto placed = placed_.extract(handle);
  if (placed.empty()) {
    return std::unexpected(kNotCreated);
  }
  visibility_.Remove(handle);
  return Discard(handle, placed.mapped());
}

std::expected<bool, std::string> World::Discard(uint32_t handle, Placed& placed) {
  // A wrapper removes its own entity: a particle first plays its end cap.
  if (auto* effect = std::get_if<Effect>(&placed)) {
    const bool live = (*effect)->Handle().has_value();
    (*effect)->Remove();
    return live;
  }
  if (auto* label = std::get_if<Label>(&placed)) {
    const bool live = (*label)->Handle().has_value();
    (*label)->Remove();
    return live;
  }

  // The world that created any other entity removes it.
  auto world = Entities();
  if (!world) {
    return std::unexpected(world.error());
  }
  return (*world)->RemoveEntity(handle);
}

std::expected<void, std::string> World::SetHidden(uint32_t handle, int32_t slot, bool hidden) {
  // Only the mod's own entities take a limit, so a mod cannot keep a player's
  // hero or the map's entities from a client.
  if (!placed_.contains(handle)) {
    return std::unexpected(kNotCreated);
  }

  // Showing the entity again needs no hook.
  if (!hidden) {
    visibility_.Unhide(slot, handle);
    return {};
  }
  if (auto limited = Limit(); !limited) {
    return limited;
  }
  visibility_.Hide(slot, handle);
  return {};
}

std::expected<void, std::string> World::ShowOnlyTo(
    uint32_t handle, const google::protobuf::RepeatedField<int32_t>& players) {
  // Only the mod's own entities take a limit, as for SetHidden.
  if (!placed_.contains(handle)) {
    return std::unexpected(kNotCreated);
  }
  const auto slots = Visibility::Audience(players);
  if (!slots) {
    return std::unexpected(slots.error());
  }
  if (auto limited = Limit(); !limited) {
    return limited;
  }
  visibility_.ShowOnlyTo(handle, *slots);
  return {};
}

std::expected<void, std::string> World::Limit() {
  // The engine sends only what its transmit pass allows, so a limit needs the
  // shared transmit hook.
  if (auto transmit = services_.Transmit(); !transmit) {
    return transmit;
  }

  // The world's entities find what is parented to a limited one. Without them
  // the limit still holds for the entity itself.
  static_cast<void>(Entities());
  return {};
}

}  // namespace modlock::wasm
