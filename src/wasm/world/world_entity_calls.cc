#include <cstdint>
#include <deque>
#include <expected>
#include <optional>
#include <string>
#include <string_view>
#include <utility>
#include <variant>
#include <vector>

#include "gameinterop/finite.h"
#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/keyvalues.h"
#include "wasm/core/batch.h"
#include "wasm/core/entity_rules.h"
#include "wasm/core/lowercase.h"
#include "wasm/core/text_values.h"
#include "wasm/fields/entity_fields.h"
#include "wasm/game/game.h"
#include "wasm/game/game_internal.h"
#include "wasm/world/world.h"

namespace modlock::wasm {

namespace {

// kNotLive refuses a move of an entity that is gone.
constexpr char kNotLive[] = "no live entity has that handle";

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

// Listed answers a search with the entities it found.
entities::EntitiesResponse Listed(const std::vector<uint32_t>& found) {
  entities::EntitiesResponse response;
  response.mutable_entities()->Add(found.begin(), found.end());
  return response;
}

}  // namespace

gameinterop::WorldEntities::Preparation World::WriteBeforeSpawn(
    const google::protobuf::RepeatedPtrField<fields::FieldWrite>& fields) {
  // The entity is not networked yet, so its fields need no change notice.
  return {
      .check = [this, &fields](const void* schema) -> std::expected<void, std::string> {
        for (const auto& write : fields) {
          auto checked = CheckStore(services_, schema, write.class_name(), write.field(),
                                    write.type(), write.value(), mod_, addon_);
          if (!checked) {
            return std::unexpected(checked.error());
          }
        }
        return {};
      },
      .write = [this, &fields](void* created) -> std::expected<void, std::string> {
        for (const auto& write : fields) {
          auto stored = StoreField(services_, created, write.class_name(), write.field(),
                                   write.type(), write.value(), mod_, addon_);
          if (!stored) {
            return stored;
          }
        }
        return {};
      },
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
  placed_.Hold(*entity, Plain{});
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

  if (EqualIgnoringCase(request.input(), kSetScale)) {
    RecordScale(request.entity());
  }
  return Alive(
      (*world)->FireInput(request.entity(), request.input(), Value(request.value()), activator));
}

void World::RecordScale(uint32_t entity) {
  if (placed_.Contains(entity) || scaled_.Contains(entity)) {
    return;
  }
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
  return ShowToAll(request.entity());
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
  const auto dropped = DropNonfinite(pose);
  const auto moved = Move(request.entity(), pose);
  if (!moved) {
    return std::unexpected(moved.error());
  }
  if (!*moved) {
    return std::unexpected(kNotLive);
  }
  WarnDropped("MoveEntity", dropped);
  return {};
}

std::expected<entities::MoveEntitiesResponse, std::string> World::MoveEntities(
    const entities::MoveEntitiesRequest& request) {
  // Refuse too many entities, or a list that doesn't match them, before anything
  // moves.
  if (auto fits = CheckBatch(request.entities_size(), kMaxBatchEntities, "moves", "entities");
      !fits) {
    return std::unexpected(fits.error());
  }
  const auto& positions = request.positions();
  const auto& facings = request.facings();
  const auto& velocities = request.velocities();
  for (const auto* list : {&positions, &facings, &velocities}) {
    if (!list->empty() && list->size() != 3 * request.entities_size()) {
      return std::unexpected("each list needs three numbers for each entity");
    }
  }

  entities::MoveEntitiesResponse response;
  auto* result = response.mutable_result();
  for (int at = 0; at < request.entities_size(); ++at) {
    // Take the entity's three numbers from each list the mod gave.
    const int first = 3 * at;
    Pose pose;
    if (!positions.empty()) {
      auto& position = pose.position.emplace();
      position.set_x(positions[first]);
      position.set_y(positions[first + 1]);
      position.set_z(positions[first + 2]);
    }
    if (!facings.empty()) {
      auto& facing = pose.facing.emplace();
      facing.set_pitch(facings[first]);
      facing.set_yaw(facings[first + 1]);
      facing.set_roll(facings[first + 2]);
    }
    if (!velocities.empty()) {
      pose.velocity = {velocities[first], velocities[first + 1], velocities[first + 2]};
    }

    // Move it when every number is finite, and name it when it did not move.
    std::string refused = kNonfinite;
    if (DropNonfinite(pose).empty()) {
      const auto moved = Move(request.entities(at), pose);
      if (moved && *moved) {
        continue;
      }
      refused = moved ? kNotLive : moved.error();
    }
    if (result->unmoved().empty()) {
      result->set_error(refused);
    }
    result->add_unmoved(request.entities(at));
  }
  return response;
}

std::expected<void, std::string> World::PushEntity(const entities::PushEntityRequest& request) {
  // Refuse a push that is not finite before either part of it moves the entity.
  const auto velocity = Floats(request.velocity());
  const auto spin = Floats(request.spin());
  if (!gameinterop::AllFinite(velocity) || !gameinterop::AllFinite(spin)) {
    return std::unexpected(kNonfinite);
  }

  // Add the motion through the engine's impulse calls.
  auto dynamics = services_.Dynamics();
  if (!dynamics) {
    return std::unexpected(dynamics.error());
  }
  auto entity = LiveEntity(services_.EntitySystem(), request.entity());
  if (!entity) {
    return std::unexpected(entity.error());
  }
  (*dynamics)->push(*entity, velocity.data());
  if (request.has_spin()) {
    (*dynamics)->spin(*entity, spin.data());
  }
  return {};
}

std::expected<entities::EntitiesResponse, std::string> World::FindEntities(
    const entities::FindEntitiesRequest& request) {
  return Entities()
      .and_then([&](auto* world) { return world->Find(request.class_name()); })
      .transform(Listed);
}

std::expected<entities::EntitiesResponse, std::string> World::FindEntitiesByName(
    const entities::FindEntitiesByNameRequest& request) {
  return Entities()
      .and_then([&](auto* world) { return world->FindByName(request.name()); })
      .transform(Listed);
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

}  // namespace modlock::wasm
