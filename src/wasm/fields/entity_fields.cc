//go:build deps_only

#include "wasm/fields/entity_fields.h"

#include <cstring>
#include <optional>
#include <string>
#include <string_view>
#include <utility>

#include "modlock/gameinterop/native_memory.h"
#include "wasm/entity_rules.h"
#include "wasm/fields/field_storage.h"
#include "wasm/game/game.h"
#include "wasm/game/game_internal.h"
#include "wasm/text_values.h"

namespace modlock::wasm {

namespace {

// kMaxString bounds the bytes ReadField copies for a string field.
constexpr size_t kMaxString = 256;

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

// MovementServices returns the address of the field at offset in the
// movement services of entity, a pawn that must derive pawn_class. actual
// is the entity's schema class.
std::expected<unsigned char*, std::string> MovementServices(GameServices& services, void* entity,
                                                            const void* actual,
                                                            const std::string& pawn_class,
                                                            size_t offset) {
  if (!services.Derives(actual, pawn_class)) {
    return std::unexpected("the entity is a " +
                           std::string(gameinterop::SchemaClassNameOf(actual)) + ", not a " +
                           pawn_class);
  }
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
// class_name names, as IsModelClass lists, through its body component,
// including CBaseAnimGraphController for animated model entities.
// actual is the entity's schema class.
std::expected<unsigned char*, std::string> ModelPart(GameServices& services, void* entity,
                                                     const void* actual,
                                                     const std::string& class_name) {
  // An animated model owns the legacy controller in its specialized body component.
  if (class_name == "CBaseAnimGraphController" && !services.Derives(actual, "CBaseAnimGraph")) {
    return std::unexpected("the entity has no animation controller");
  }

  // Only a model entity's scene node is a skeleton instance holding a model
  // state; any entity has a scene node.
  if (class_name != "CGameSceneNode" && !services.Derives(actual, "CBaseModelEntity")) {
    return std::unexpected("the entity is a " +
                           std::string(gameinterop::SchemaClassNameOf(actual)) + ", which has no " +
                           class_name);
  }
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

// VisitNumber calls visit with a zero of the C++ type a number field stores,
// and reports whether type is one.
template <typename Visit>
bool VisitNumber(fields::FieldType type, Visit visit) {
  switch (type) {
    case fields::FIELD_TYPE_INT8:
      visit(int8_t{});
      return true;
    case fields::FIELD_TYPE_INT16:
      visit(int16_t{});
      return true;
    case fields::FIELD_TYPE_INT32:
      visit(int32_t{});
      return true;
    case fields::FIELD_TYPE_UINT8:
      visit(uint8_t{});
      return true;
    case fields::FIELD_TYPE_UINT16:
      visit(uint16_t{});
      return true;
    case fields::FIELD_TYPE_UINT32:
    case fields::FIELD_TYPE_HANDLE:
      visit(uint32_t{});
      return true;
    case fields::FIELD_TYPE_FLOAT32:
      visit(float{});
      return true;
    case fields::FIELD_TYPE_FLOAT64:
      visit(double{});
      return true;
    default:
      return false;
  }
}

// ReadText copies the text a string field points to, at most kMaxString bytes
// of it.
std::string ReadText(const char* text) {
  std::string copy;
  char next = 0;
  while (text != nullptr && copy.size() < kMaxString &&
         gameinterop::ReadNative(text + copy.size(), &next, 1) && next != '\0') {
    copy.push_back(next);
  }
  return copy;
}

}  // namespace

std::expected<fields::FieldValue, std::string> Decode(fields::FieldType type,
                                                      const unsigned char* bytes) {
  // Copy a number out of the field's bytes.
  const auto as = [bytes]<typename T>(T value) {
    std::memcpy(&value, bytes, sizeof(value));
    return value;
  };
  fields::FieldValue value;
  if (VisitNumber(type, [&](auto zero) { value.set_number(as(zero)); })) {
    return value;
  }

  // Read the types a number does not hold.
  switch (type) {
    case fields::FIELD_TYPE_BOOL:
      value.set_boolean(bytes[0] != 0);
      break;
    case fields::FIELD_TYPE_INT64:
    case fields::FIELD_TYPE_UINT64:
      // An unsigned value travels as the signed integer of the same bits.
      value.set_integer(as(int64_t{}));
      break;
    case fields::FIELD_TYPE_VECTOR:
      SetVector(value.mutable_vector(), as(std::array<float, 3>{}));
      break;
    case fields::FIELD_TYPE_STRING:
      // The field points to the characters; an empty pointer is empty text.
      value.set_text(ReadText(as(static_cast<const char*>(nullptr))));
      break;
    default:
      return std::unexpected("the field type is unknown");
  }
  return value;
}

std::expected<FieldBytes, std::string> Encode(fields::FieldType type,
                                              const fields::FieldValue& value) {
  // Write the value as the field's type, and note the form the type reads as.
  FieldBytes bytes{};
  const auto put = [&bytes](const auto& stored) {
    std::memcpy(bytes.data(), &stored, sizeof(stored));
  };
  auto form = fields::FieldValue::kNumber;
  if (!VisitNumber(type, [&]<typename T>(T) { put(static_cast<T>(value.number())); })) {
    switch (type) {
      case fields::FIELD_TYPE_BOOL:
        form = fields::FieldValue::kBoolean;
        bytes[0] = value.boolean() ? 1 : 0;
        break;
      case fields::FIELD_TYPE_INT64:
      case fields::FIELD_TYPE_UINT64:
        form = fields::FieldValue::kInteger;
        put(value.integer());
        break;
      case fields::FIELD_TYPE_VECTOR:
        form = fields::FieldValue::kVector;
        put(Floats(value.vector()));
        break;
      case fields::FIELD_TYPE_STRING:
        return std::unexpected("a list of text cannot be written");
      default:
        return std::unexpected("the field type is unknown");
    }
  }
  if (value.value_case() != form) {
    return std::unexpected("the value does not fit the field type");
  }
  return bytes;
}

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
  // Resolve the field's offset and check it holds the requested type.
  auto found = services.Field(class_name, field);
  if (!found) {
    return std::unexpected(found.error());
  }
  if (auto holds = Holds(*found, type, list, class_name, field); !holds) {
    return std::unexpected(holds.error());
  }

  // The offset belongs to class_name, so the entity must be one.
  auto actual = gameinterop::SchemaClassOfEntity(entity, gameinterop::ReadNative);
  if (!actual) {
    return std::unexpected(actual.error());
  }

  // The game rules are not an entity: their proxy entity points to them and
  // sends their fields, so a rules field is read and written through it.
  if (IsRulesClass(class_name) && services.Derives(*actual, "CGameRulesProxy")) {
    auto rules = services.Rules();
    if (!rules) {
      return std::unexpected(rules.error());
    }
    return static_cast<unsigned char*>(*rules) + found->offset;
  }
  if (IsModelClass(class_name)) {
    auto part = ModelPart(services, entity, *actual, class_name);
    if (!part) {
      return std::unexpected(part.error());
    }
    return *part + found->offset;
  }
  if (const auto pawn = MovementPawn(class_name); !pawn.empty()) {
    return MovementServices(services, entity, *actual, std::string(pawn), found->offset);
  }
  if (!services.Derives(*actual, class_name)) {
    return std::unexpected("the entity is a " +
                           std::string(gameinterop::SchemaClassNameOf(*actual)) + ", not a " +
                           class_name);
  }
  return static_cast<unsigned char*>(entity) + found->offset;
}

std::expected<void, std::string> StoreField(GameServices& services, void* entity,
                                            const std::string& class_name, const std::string& field,
                                            fields::FieldType type, const fields::FieldValue& value,
                                            std::string_view mod, std::string_view addon) {
  // Refuse a field that names a console line or a script, then find the
  // field the value goes to.
  if (auto refused = RefuseField(field); !refused.empty()) {
    return std::unexpected(std::move(refused));
  }
  auto address = FieldAddress(services, entity, class_name, field, type, false);
  if (!address) {
    return std::unexpected(address.error());
  }

  // Text goes only to a symbol field, as a pointer to an interned copy with
  // the mod's content addon in place of {addon}. A CUtlString owns its
  // characters, and the game would free a pointer it did not allocate.
  if (type == fields::FIELD_TYPE_STRING) {
    auto found = services.Field(class_name, field);
    if (!found) {
      return std::unexpected(found.error());
    }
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
    const char* text = interned->data();
    if (!gameinterop::WriteNative(*address, &text, sizeof(text))) {
      return std::unexpected("cannot write " + class_name + "." + field);
    }
    return {};
  }

  // Encode the value.
  auto bytes = Encode(type, value);
  if (!bytes) {
    return std::unexpected(bytes.error());
  }

  // Write the bytes into the entity.
  if (!gameinterop::WriteNative(*address, bytes->data(), Size(type))) {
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
