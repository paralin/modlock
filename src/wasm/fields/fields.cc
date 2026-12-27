//go:build deps_only

#include "wasm/fields/fields.h"

#include <algorithm>
#include <array>
#include <iostream>
#include <utility>
#include <vector>

#include "modlock/gameinterop/native_memory.h"
#include "wasm/fields/entity_fields.h"
#include "wasm/fields/field_storage.h"
#include "wasm/game/game.h"
#include "wasm/game/game_internal.h"

namespace modlock::wasm {

namespace {

// Reserve gives list room for count elements of stride bytes, or returns
// false. A list that is too short takes a larger buffer from the game's
// allocator, which the game frees with the list. The old buffer is left to the
// game since its owner is unknown, and doubling bounds what that leaves
// behind.
bool Reserve(ListHeader& list, int32_t count, size_t stride) {
  if (count <= list.capacity) {
    return true;
  }
  const int32_t capacity = std::clamp(2 * list.capacity, count, kMaxList);
  void* grown = gameinterop::AllocateNative(static_cast<size_t>(capacity) * stride);
  if (grown == nullptr) {
    return false;
  }
  list.elements = grown;
  list.capacity = capacity;
  return true;
}

// kMaxValues bounds the values one ReadFields call reads. The mod's time budget
// is not checked while the host reads, so the bound keeps a call within a few
// tens of milliseconds.
constexpr int64_t kMaxValues = 10000;

// List is a list field of an entity: its address and the header read there.
struct List {
  unsigned char* address;
  ListHeader header;
};

// OpenList finds the list field request names on entity and reads its header.
template <typename Request>
std::expected<List, std::string> OpenList(GameServices& services, void* entity,
                                          const Request& request) {
  auto address =
      FieldAddress(services, entity, request.class_name(), request.field(), request.type(), true);
  if (!address) {
    return std::unexpected(address.error());
  }
  auto header = ReadList(*address);
  if (!header) {
    return std::unexpected(header.error());
  }
  return List{.address = *address, .header = *header};
}

}  // namespace

std::expected<fields::FieldResponse, std::string> Fields::ReadField(
    const fields::ReadFieldRequest& request) {
  return ReadEntityField(services_, request);
}

std::expected<fields::ReadFieldsResponse, std::string> Fields::ReadFields(
    const fields::ReadFieldsRequest& request) {
  // Refuse a call that would hold up the frame.
  const auto values =
      int64_t{std::max(request.entities_size(), 1)} * std::max(request.fields_size(), 1);
  if (values > kMaxValues) {
    return std::unexpected("a call reads at most " + std::to_string(kMaxValues) +
                           " values, and this one asks for " + std::to_string(values));
  }

  // Give each field a column and a reader.
  fields::ReadFieldsResponse response;
  auto* read = response.mutable_read();
  std::vector<FieldReader> readers;
  readers.reserve(request.fields_size());
  for (const auto& name : request.fields()) {
    if (Size(name.type()) == 0) {
      return std::unexpected("the field type is unknown");
    }
    readers.emplace_back(services_, name);
    read->add_columns();
  }

  for (const auto handle : request.entities()) {
    // Note an entity that is gone.
    const auto entity = LiveEntity(handle);
    if (!entity) {
      read->add_gone(handle);
      continue;
    }
    read->add_entities(handle);

    // Read each field into its column. A field that can't be read, as when the
    // entity's class can't, keeps its place, so the columns stay in step.
    const auto schema = gameinterop::SchemaClassOfEntity(*entity, gameinterop::ReadNative);
    for (size_t at = 0; at < readers.size(); ++at) {
      auto& column = *read->mutable_columns(static_cast<int>(at));
      const auto value =
          schema ? readers[at].Read(*entity, *schema)
                 : std::expected<fields::FieldValue, std::string>(std::unexpected(schema.error()));
      AddValue(request.fields(static_cast<int>(at)).type(), value ? &*value : nullptr, column);
      if (value) {
        continue;
      }
      if (column.refused().empty()) {
        column.set_error(value.error());
      }
      column.add_refused(handle);
    }
  }
  return response;
}

std::expected<void, std::string> Fields::WriteField(const fields::WriteFieldRequest& request) {
  // Find the entity and store the value in its field.
  auto entity = LiveEntity(request.entity());
  if (!entity) {
    return std::unexpected(entity.error());
  }
  auto stored = StoreField(services_, *entity, request.class_name(), request.field(),
                           request.type(), request.value(), world_.Mod(), world_.Addon());
  if (!stored) {
    return stored;
  }

  // Tell the engine to send the changed field.
  if (!gameinterop::NotifyEntityStateChanged(*entity)) {
    return std::unexpected("cannot replicate " + request.class_name() + "." + request.field());
  }

  // A client builds a client UI entity's panel only when it creates the
  // entity, so a new layout reaches connected players through a full update,
  // which creates every entity again.
  if (request.field() == "m_DialogXMLName") {
    rebuild_panels_ = true;
  }
  return {};
}

void Fields::Frame() {
  // One full update serves every layout written in the frame.
  if (!std::exchange(rebuild_panels_, false)) {
    return;
  }
  auto updates = services_.FullUpdates();
  if (!updates) {
    std::cerr << "panel layouts: " << updates.error() << '\n';
    return;
  }
  (*updates)->RequestAll();
}

std::expected<fields::FieldListResponse, std::string> Fields::ReadFieldList(
    const fields::ReadFieldRequest& request) {
  // Find the entity, the list field's address and its header.
  auto entity = LiveEntity(request.entity());
  if (!entity) {
    return std::unexpected(entity.error());
  }
  const auto stride = Size(request.type());
  if (stride == 0) {
    return std::unexpected("the field type is unknown");
  }
  auto list = OpenList(services_, *entity, request);
  if (!list) {
    return std::unexpected(list.error());
  }

  // Copy every element through the operating system, then decode each.
  std::vector<unsigned char> bytes(static_cast<size_t>(list->header.size) * stride);
  if (!bytes.empty() &&
      !gameinterop::ReadNative(list->header.elements, bytes.data(), bytes.size())) {
    return std::unexpected("cannot read " + request.class_name() + "." + request.field());
  }
  fields::FieldListResponse response;
  for (size_t at = 0; at < bytes.size(); at += stride) {
    auto value = Decode(request.type(), &bytes[at]);
    if (!value) {
      return std::unexpected(value.error());
    }
    *response.add_values() = std::move(*value);
  }
  return response;
}

std::expected<void, std::string> Fields::WriteFieldList(
    const fields::WriteFieldListRequest& request) {
  // Find the entity and encode every value.
  auto entity = LiveEntity(request.entity());
  if (!entity) {
    return std::unexpected(entity.error());
  }
  const auto stride = Size(request.type());
  if (stride == 0) {
    return std::unexpected("the field type is unknown");
  }
  if (request.values_size() > kMaxList) {
    return std::unexpected("the list is too long");
  }
  std::vector<unsigned char> bytes;
  for (const auto& value : request.values()) {
    auto encoded = Encode(request.type(), value);
    if (!encoded) {
      return std::unexpected(encoded.error());
    }
    bytes.insert(bytes.end(), encoded->begin(), encoded->begin() + stride);
  }

  // Find the list field's address and its header.
  auto list = OpenList(services_, *entity, request);
  if (!list) {
    return std::unexpected(list.error());
  }

  const auto count = request.values_size();
  if (!Reserve(list->header, count, stride)) {
    return std::unexpected("cannot grow " + request.field());
  }

  // Fill the elements before the header, so the list never counts an element
  // that is not there.
  const std::string name = request.class_name() + "." + request.field();
  if (!bytes.empty() &&
      !gameinterop::WriteNative(list->header.elements, bytes.data(), bytes.size())) {
    return std::unexpected("cannot write " + name);
  }
  list->header.size = count;
  if (!gameinterop::WriteNative(list->address, &list->header, sizeof(list->header))) {
    return std::unexpected("cannot write " + name);
  }
  if (!gameinterop::NotifyEntityStateChanged(*entity)) {
    return std::unexpected("cannot replicate " + name);
  }
  return {};
}

std::expected<entities::EntityClassResponse, std::string> Fields::EntityClass(
    const entities::EntityRequest& request) {
  // Find the entity and its schema class.
  auto entity = LiveEntity(request.entity());
  if (!entity) {
    return std::unexpected(entity.error());
  }
  auto schema = gameinterop::SchemaClassOfEntity(*entity, gameinterop::ReadNative);
  if (!schema) {
    return std::unexpected(schema.error());
  }

  // Answer the class and designer names.
  entities::EntityClassResponse response;
  auto* name = response.mutable_name();
  name->set_class_name(std::string(gameinterop::SchemaClassNameOf(*schema)));
  name->set_designer_name(std::string(gameinterop::DesignerName(*entity)));
  return response;
}

std::expected<entities::EntityNameResponse, std::string> Fields::EntityName(
    const entities::EntityRequest& request) {
  auto entity = LiveEntity(request.entity());
  if (!entity) {
    return std::unexpected(entity.error());
  }
  entities::EntityNameResponse response;
  response.set_name(std::string(gameinterop::EntityName(*entity)));
  return response;
}

std::expected<Fields::Placement, std::string> Fields::PlacementOf(uint32_t handle) {
  // Find the entity and read its scene node's origin and angles.
  auto entity = LiveEntity(handle);
  if (!entity) {
    return std::unexpected(entity.error());
  }
  const auto origin = SceneVector(services_, *entity, "m_vecAbsOrigin");
  const auto angles = SceneVector(services_, *entity, "m_angAbsRotation");
  if (!origin || !angles) {
    return std::unexpected("the entity has no place in the world");
  }

  // Add the velocity when the engine's call resolves.
  Placement placement{.origin = *origin, .angles = *angles, .velocity = std::nullopt};
  if (auto dynamics = services_.Dynamics()) {
    (*dynamics)->velocity(*entity, placement.velocity.emplace().data());
  }
  return placement;
}

std::expected<entities::EntityPositionResponse, std::string> Fields::EntityPosition(
    const entities::EntityRequest& request) {
  const auto place = PlacementOf(request.entity());
  if (!place) {
    return std::unexpected(place.error());
  }
  entities::EntityPositionResponse response;
  auto* placement = response.mutable_placement();
  SetVector(placement->mutable_position(), place->origin);
  SetAngles(placement->mutable_facing(), place->angles);
  if (place->velocity) {
    SetVector(placement->mutable_velocity(), *place->velocity);
  }
  return response;
}

std::expected<entities::EntityPositionsResponse, std::string> Fields::EntityPositions(
    const entities::EntityPositionsRequest& request) {
  entities::EntityPositionsResponse response;
  auto* placements = response.mutable_placements();
  placements->mutable_entities()->Reserve(request.entities_size());
  placements->mutable_values()->Reserve(request.entities_size() * 9);
  for (const auto handle : request.entities()) {
    // Leave out an entity that is gone.
    const auto place = PlacementOf(handle);
    if (!place) {
      continue;
    }
    placements->add_entities(handle);
    const auto velocity = place->velocity.value_or(std::array<float, 3>{});
    for (const auto& part : {place->origin, place->angles, velocity}) {
      placements->mutable_values()->Add(part.begin(), part.end());
    }
  }
  return response;
}

}  // namespace modlock::wasm
