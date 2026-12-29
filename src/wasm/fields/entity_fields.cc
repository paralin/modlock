//go:build deps_only

#include "wasm/fields/entity_fields.h"

#include <cstring>
#include <optional>
#include <string>
#include <string_view>
#include <utility>

#include "modlock/gameinterop/native_memory.h"
#include "wasm/core/entity_rules.h"
#include "wasm/core/text_values.h"
#include "wasm/fields/field_storage.h"
#include "wasm/game/game.h"
#include "wasm/game/game_internal.h"

namespace modlock::wasm {

namespace {

// IsRulesClass reports whether class_name is one of the classes that declare
// the game rules' fields.
bool IsRulesClass(const std::string& class_name) {
  return class_name == "CGameRules" || class_name == "CTeamplayRules" ||
         class_name == "CCitadelGameRules";
}

// IsModelClass reports whether class_name is a part of an entity's model that
// its body component holds: the scene node, a model entity's skeleton
// instance, model state, or legacy animation controller. The entity sends
// their fields.
bool IsModelClass(const std::string& class_name) {
  return class_name == "CGameSceneNode" || class_name == "CSkeletonInstance" ||
         class_name == "CModelState" || class_name == "CBaseAnimGraphController";
}

// MovementPawn returns the pawn class whose movement services class_name is,
// or an empty string when class_name is not a movement services class. The
// pawn's m_pMovementServices points to the services, which no entity holds.
std::string_view MovementPawn(const std::string& class_name) {
  if (class_name == "CPlayer_MovementServices") {
    return "CBasePlayerPawn";
  }
  if (class_name == "CCitadelPlayer_MovementServices") {
    return "CCitadelPlayerPawn";
  }
  if (class_name == "CCitadelObserver_MovementServices") {
    return "CCitadelObserverPawn";
  }
  return {};
}

// CheckHolds refuses an entity of the schema class actual that has no fields
// of class_name, in itself or in a part FieldAddress reaches through it.
std::expected<void, std::string> CheckHolds(GameServices& services, const void* actual,
                                            const std::string& class_name) {
  const auto refuse = [&](const std::string& why) {
    return std::unexpected("the entity is a " +
                           std::string(gameinterop::SchemaClassNameOf(actual)) + ", " + why);
  };

  // The game rules' proxy entity holds their fields.
  if (IsRulesClass(class_name) && services.Derives(actual, "CGameRulesProxy")) {
    return {};
  }

  // An animated model owns the legacy controller, and only a model entity's
  // scene node is a skeleton instance holding a model state. Any entity has a
  // scene node.
  if (IsModelClass(class_name)) {
    if (class_name == "CBaseAnimGraphController" && !services.Derives(actual, "CBaseAnimGraph")) {
      return std::unexpected("the entity has no animation controller");
    }
    if (class_name != "CGameSceneNode" && !services.Derives(actual, "CBaseModelEntity")) {
      return refuse("which has no " + class_name);
    }
    return {};
  }

  // A pawn holds its movement services, and any other class its own fields.
  const std::string pawn(MovementPawn(class_name));
  const auto& holder = pawn.empty() ? class_name : pawn;
  if (!services.Derives(actual, holder)) {
    return refuse("not a " + holder);
  }
  return {};
}

// CheckField finds a schema field whose storage holds a value of type, or a
// list of them when list is set, on an entity of the schema class actual.
std::expected<gameinterop::SchemaField, std::string> CheckField(GameServices& services,
                                                                const void* actual,
                                                                const std::string& class_name,
                                                                const std::string& field,
                                                                fields::FieldType type, bool list) {
  auto found = services.Field(class_name, field);
  if (!found) {
    return std::unexpected(found.error());
  }
  if (auto holds = Holds(*found, type, list, class_name, field); !holds) {
    return std::unexpected(holds.error());
  }
  if (auto holds = CheckHolds(services, actual, class_name); !holds) {
    return std::unexpected(holds.error());
  }
  return *found;
}

// MovementServices returns the address of the field at offset in the
// movement services of entity, a pawn.
std::expected<unsigned char*, std::string> MovementServices(GameServices& services, void* entity,
                                                            size_t offset) {
  auto field = services.Field("CBasePlayerPawn", "m_pMovementServices");
  if (!field) {
    return std::unexpected(field.error());
  }
  unsigned char* movement = nullptr;
  std::memcpy(&movement, static_cast<unsigned char*>(entity) + field->offset, sizeof(movement));
  if (movement == nullptr) {
    return std::unexpected("the pawn has no movement services");
  }
  return movement + offset;
}

// ModelPart returns the address of the part of entity's model that
// class_name names, as IsModelClass lists, through its body component. The
// entity's class must pass CheckHolds.
std::expected<unsigned char*, std::string> ModelPart(GameServices& services, void* entity,
                                                     const std::string& class_name) {
  auto body = services.Field("CBaseEntity", "m_CBodyComponent");
  if (!body) {
    return std::unexpected(body.error());
  }
  // Resolve the live body component before selecting its embedded controller or scene node.
  unsigned char* component = nullptr;
  if (!gameinterop::ReadNative(static_cast<unsigned char*>(entity) + body->offset, &component,
                               sizeof(component)) ||
      component == nullptr) {
    return std::unexpected("the entity has no body component");
  }
  if (class_name == "CBaseAnimGraphController") {
    auto controller = services.Field("CBodyComponentBaseAnimGraph", "m_animationController");
    if (!controller) {
      return std::unexpected(controller.error());
    }
    return component + controller->offset;
  }

  // Scene, skeleton and model state fields use the body's scene node.
  auto node = services.Field("CBodyComponent", "m_pSceneNode");
  if (!node) {
    return std::unexpected(node.error());
  }
  unsigned char* scene = nullptr;
  if (!gameinterop::ReadNative(component + node->offset, &scene, sizeof(scene)) ||
      scene == nullptr) {
    return std::unexpected("the entity has no scene node");
  }
  if (class_name != "CModelState") {
    return scene;
  }

  // The skeleton instance embeds the model state.
  auto state = services.Field("CSkeletonInstance", "m_modelState");
  if (!state) {
    return std::unexpected(state.error());
  }
  return scene + state->offset;
}

// Locate returns the address of the field at offset in class_name, on an entity
// of the schema class actual, which must pass CheckHolds.
std::expected<unsigned char*, std::string> Locate(GameServices& services, void* entity,
                                                  const void* actual, const std::string& class_name,
                                                  size_t offset) {
  // The game rules are not an entity: their proxy entity points to them and
  // sends their fields, so a rules field is read and written through it.
  if (IsRulesClass(class_name) && services.Derives(actual, "CGameRulesProxy")) {
    auto rules = services.Rules();
    if (!rules) {
      return std::unexpected(rules.error());
    }
    return static_cast<unsigned char*>(*rules) + offset;
  }
  if (IsModelClass(class_name)) {
    auto part = ModelPart(services, entity, class_name);
    if (!part) {
      return std::unexpected(part.error());
    }
    return *part + offset;
  }
  if (!MovementPawn(class_name).empty()) {
    return MovementServices(services, entity, offset);
  }
  return static_cast<unsigned char*>(entity) + offset;
}

}  // namespace

std::expected<fields::FieldResponse, std::string> ReadValue(const unsigned char* address,
                                                            fields::FieldType type,
                                                            const std::string& name) {
  FieldBytes bytes{};
  if (!gameinterop::ReadNative(address, bytes.data(), Size(type))) {
    return std::unexpected("cannot read " + name);
  }
  auto value = Decode(type, bytes.data());
  if (!value) {
    return std::unexpected(value.error());
  }
  fields::FieldResponse response;
  *response.mutable_value() = std::move(*value);
  return response;
}

std::expected<unsigned char*, std::string> FieldAddress(GameServices& services, void* entity,
                                                        const std::string& class_name,
                                                        const std::string& field,
                                                        fields::FieldType type, bool list) {
  // Resolve the field's offset and check that the entity's class holds it.
  auto actual = gameinterop::SchemaClassOfEntity(entity, gameinterop::ReadNative);
  if (!actual) {
    return std::unexpected(actual.error());
  }
  auto found = CheckField(services, *actual, class_name, field, type, list);
  if (!found) {
    return std::unexpected(found.error());
  }
  return Locate(services, entity, *actual, class_name, found->offset);
}

std::expected<FieldStore, std::string> CheckStore(GameServices& services, const void* schema,
                                                  const std::string& class_name,
                                                  const std::string& field, fields::FieldType type,
                                                  const fields::FieldValue& value,
                                                  std::string_view mod, std::string_view addon) {
  // Refuse a field that names a console line or a script, then find the
  // field the value goes to.
  if (auto refused = RefuseField(field); !refused.empty()) {
    return std::unexpected(std::move(refused));
  }
  auto found = CheckField(services, schema, class_name, field, type, false);
  if (!found) {
    return std::unexpected(found.error());
  }
  if (type != fields::FIELD_TYPE_STRING) {
    auto bytes = Encode(type, value);
    if (!bytes) {
      return std::unexpected(bytes.error());
    }
    return FieldStore{.offset = found->offset, .bytes = *bytes};
  }

  // Text goes only to a symbol field, as a pointer to an interned copy with
  // the mod's content addon in place of {addon}. A CUtlString owns its
  // characters, and the game would free a pointer it did not allocate.
  if (found->type == nullptr || std::string_view(found->type) != "CUtlSymbolLarge") {
    return std::unexpected(class_name + "." + field +
                           " owns its text, so only the game can write it");
  }
  if (value.value_case() != fields::FieldValue::kText) {
    return std::unexpected("the value does not fit the field type");
  }
  const auto interned = Interned(value.text(), mod, addon);
  if (!interned) {
    return std::unexpected(class_name + "." + field + ": " + interned.error());
  }
  FieldStore store{.offset = found->offset, .bytes = {}};
  const char* text = interned->data();
  std::memcpy(store.bytes.data(), &text, sizeof(text));
  return store;
}

std::expected<void, std::string> StoreField(GameServices& services, void* entity,
                                            const std::string& class_name, const std::string& field,
                                            fields::FieldType type, const fields::FieldValue& value,
                                            std::string_view mod, std::string_view addon) {
  // Check the write by the entity's class and find where the field lies.
  auto schema = gameinterop::SchemaClassOfEntity(entity, gameinterop::ReadNative);
  if (!schema) {
    return std::unexpected(schema.error());
  }
  auto store = CheckStore(services, *schema, class_name, field, type, value, mod, addon);
  if (!store) {
    return std::unexpected(store.error());
  }
  auto address = Locate(services, entity, *schema, class_name, store->offset);
  if (!address) {
    return std::unexpected(address.error());
  }

  // Write the bytes into the entity.
  if (!gameinterop::WriteNative(*address, store->bytes.data(), Size(type))) {
    return std::unexpected("cannot write " + class_name + "." + field);
  }
  return {};
}

std::expected<fields::FieldResponse, std::string> ReadEntityField(
    GameServices& services, const fields::ReadFieldRequest& request) {
  // Find the entity and the field's address.
  auto entity = LiveEntity(request.entity());
  if (!entity) {
    return std::unexpected(entity.error());
  }
  if (Size(request.type()) == 0) {
    return std::unexpected("the field type is unknown");
  }
  auto address =
      FieldAddress(services, *entity, request.class_name(), request.field(), request.type(), false);
  if (!address) {
    return std::unexpected(address.error());
  }
  return ReadValue(*address, request.type(), request.class_name() + "." + request.field());
}

FieldReader::FieldReader(GameServices& services, const fields::FieldName& name)
    : services_(services), name_(name), full_name_(name.class_name() + "." + name.field()) {}

std::expected<fields::FieldValue, std::string> FieldReader::Read(void* entity, const void* actual) {
  // Find the field once for each run of entities of one class.
  if (actual != checked_) {
    field_ = CheckField(services_, actual, name_.class_name(), name_.field(), name_.type(), false);
    checked_ = actual;
  }
  if (!field_) {
    return std::unexpected(field_.error());
  }

  // Copy the value from where this entity keeps it.
  auto address = Locate(services_, entity, actual, name_.class_name(), field_->offset);
  if (!address) {
    return std::unexpected(address.error());
  }
  auto read = ReadValue(*address, name_.type(), full_name_);
  if (!read) {
    return std::unexpected(read.error());
  }
  return std::move(*read->mutable_value());
}

unsigned char* SceneNode(GameServices& services, void* entity) {
  // Resolve the body component's fields.
  auto body = services.Field("CBaseEntity", "m_CBodyComponent");
  auto node = services.Field("CBodyComponent", "m_pSceneNode");
  if (!body || !node) {
    return nullptr;
  }

  // Follow the body component to its scene node.
  unsigned char* component = nullptr;
  std::memcpy(&component, static_cast<unsigned char*>(entity) + body->offset, sizeof(component));
  if (component == nullptr) {
    return nullptr;
  }
  unsigned char* scene = nullptr;
  std::memcpy(&scene, component + node->offset, sizeof(scene));
  return scene;
}

std::optional<std::array<float, 3>> Origin(GameServices& services, void* entity) {
  return SceneVector(services, entity, "m_vecAbsOrigin");
}

std::optional<std::array<float, 3>> SceneVector(GameServices& services, void* entity,
                                                const std::string& field) {
  // Find the scene node and the field.
  auto* scene = SceneNode(services, entity);
  auto at = services.Field("CGameSceneNode", field);
  if (scene == nullptr || !at) {
    return std::nullopt;
  }

  // Read the node's three floats.
  std::array<float, 3> value{};
  std::memcpy(value.data(), scene + at->offset, sizeof(value));
  return value;
}

}  // namespace modlock::wasm
