#include "wasm/world/entity_fields.h"

#include <cstring>
#include <optional>
#include <string>
#include <string_view>
#include <utility>

#include "modlock/gameinterop/native_memory.h"
#include "try.h"
#include "wasm/core/services.h"
#include "wasm/core/text_values.h"
#include "wasm/core/values.h"
#include "wasm/rules.gen.h"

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
Result<unsigned char*> MovementServices(GameServices& services, void* entity, const void* actual,
                                        const std::string& pawn_class, size_t offset) {
  if (!services.Derives(actual, pawn_class)) {
    return std::unexpected("the entity is a " +
                           std::string(gameinterop::SchemaClassNameOf(actual)) + ", not a " +
                           pawn_class);
  }
  MODLOCK_TRY(field, services.Field("CBasePlayerPawn", "m_pMovementServices"));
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
Result<unsigned char*> ModelPart(GameServices& services, void* entity, const void* actual,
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
  MODLOCK_TRY(body, services.Field("CBaseEntity", "m_CBodyComponent"));
  // Resolve the live body component before selecting its embedded controller or scene node.
  unsigned char* component = nullptr;
  if (!TryRead(entity, body->offset, component) || component == nullptr) {
    return std::unexpected("the entity has no body component");
  }
  if (class_name == "CBaseAnimGraphController") {
    MODLOCK_TRY(controller, services.Field("CBodyComponentBaseAnimGraph", "m_animationController"));
    return component + controller->offset;
  }

  // Scene, skeleton and model state fields use the body's scene node.
  MODLOCK_TRY(node, services.Field("CBodyComponent", "m_pSceneNode"));
  unsigned char* scene = nullptr;
  if (!TryRead(component, node->offset, scene) || scene == nullptr) {
    return std::unexpected("the entity has no scene node");
  }
  if (class_name != "CModelState") {
    return scene;
  }

  // The skeleton instance embeds the model state.
  MODLOCK_TRY(state, services.Field("CSkeletonInstance", "m_modelState"));
  return scene + state->offset;
}

}  // namespace

Result<fields::FieldValue> Decode(fields::FieldType type, const unsigned char* bytes) {
  // Copy a scalar of type T out of the field's bytes.
  auto as = [bytes]<typename T>(T) {
    T value;
    std::memcpy(&value, bytes, sizeof(value));
    return value;
  };
  fields::FieldValue value;
  switch (type) {
    case fields::FIELD_TYPE_BOOL:
      value.set_boolean(bytes[0] != 0);
      break;
    case fields::FIELD_TYPE_INT8:
      value.set_number(as(int8_t{}));
      break;
    case fields::FIELD_TYPE_INT16:
      value.set_number(as(int16_t{}));
      break;
    case fields::FIELD_TYPE_INT32:
      value.set_number(as(int32_t{}));
      break;
    case fields::FIELD_TYPE_UINT8:
      value.set_number(as(uint8_t{}));
      break;
    case fields::FIELD_TYPE_UINT16:
      value.set_number(as(uint16_t{}));
      break;
    case fields::FIELD_TYPE_UINT32:
      value.set_number(as(uint32_t{}));
      break;
    case fields::FIELD_TYPE_INT64:
    case fields::FIELD_TYPE_UINT64:
      // An unsigned value travels as the signed integer of the same bits.
      value.set_integer(as(int64_t{}));
      break;
    case fields::FIELD_TYPE_FLOAT32:
      value.set_number(as(float{}));
      break;
    case fields::FIELD_TYPE_FLOAT64:
      value.set_number(as(double{}));
      break;
    case fields::FIELD_TYPE_VECTOR: {
      const auto vector = as(std::array<float, 3>{});
      value.mutable_vector()->set_x(vector[0]);
      value.mutable_vector()->set_y(vector[1]);
      value.mutable_vector()->set_z(vector[2]);
      break;
    }
    case fields::FIELD_TYPE_HANDLE:
      value.set_number(as(uint32_t{}));
      break;
    case fields::FIELD_TYPE_STRING: {
      // The field points to the characters; an empty pointer is empty text.
      const auto* text = as(static_cast<const char*>(nullptr));
      if (text == nullptr) {
        value.set_text("");
        break;
      }
      std::array<char, kMaxString> copy{};
      size_t length = 0;
      while (length < copy.size() && gameinterop::ReadNative(text + length, &copy[length], 1) &&
             copy[length] != '\0') {
        ++length;
      }
      value.set_text(std::string(copy.data(), length));
      break;
    }
    default:
      return std::unexpected("the field type is unknown");
  }
  return value;
}

Result<std::array<unsigned char, 12>> Encode(fields::FieldType type,
                                             const fields::FieldValue& value) {
  // Copy a scalar of type T into the field's bytes.
  std::array<unsigned char, 12> bytes{};
  auto put = [&bytes]<typename T>(T scalar) {
    std::memcpy(bytes.data(), &scalar, sizeof(scalar));
  };

  // Check that the value takes the form the field type reads as.
  auto expect = [&value](fields::FieldValue::ValueCase form) -> Result<> {
    if (value.value_case() != form) {
      return std::unexpected("the value does not fit the field type");
    }
    return {};
  };

  // Encode the value as the field type's bytes.
  Result<> fits;
  const double number = value.number();
  switch (type) {
    case fields::FIELD_TYPE_BOOL:
      fits = expect(fields::FieldValue::kBoolean);
      bytes[0] = value.boolean() ? 1 : 0;
      break;
    case fields::FIELD_TYPE_INT8:
      fits = expect(fields::FieldValue::kNumber);
      put(static_cast<int8_t>(number));
      break;
    case fields::FIELD_TYPE_INT16:
      fits = expect(fields::FieldValue::kNumber);
      put(static_cast<int16_t>(number));
      break;
    case fields::FIELD_TYPE_INT32:
      fits = expect(fields::FieldValue::kNumber);
      put(static_cast<int32_t>(number));
      break;
    case fields::FIELD_TYPE_UINT8:
      fits = expect(fields::FieldValue::kNumber);
      put(static_cast<uint8_t>(number));
      break;
    case fields::FIELD_TYPE_UINT16:
      fits = expect(fields::FieldValue::kNumber);
      put(static_cast<uint16_t>(number));
      break;
    case fields::FIELD_TYPE_UINT32:
      fits = expect(fields::FieldValue::kNumber);
      put(static_cast<uint32_t>(number));
      break;
    case fields::FIELD_TYPE_INT64:
    case fields::FIELD_TYPE_UINT64:
      fits = expect(fields::FieldValue::kInteger);
      put(value.integer());
      break;
    case fields::FIELD_TYPE_FLOAT32:
      fits = expect(fields::FieldValue::kNumber);
      put(static_cast<float>(number));
      break;
    case fields::FIELD_TYPE_FLOAT64:
      fits = expect(fields::FieldValue::kNumber);
      put(number);
      break;
    case fields::FIELD_TYPE_VECTOR:
      fits = expect(fields::FieldValue::kVector);
      put(Floats(value.vector()));
      break;
    case fields::FIELD_TYPE_HANDLE:
      fits = expect(fields::FieldValue::kNumber);
      put(static_cast<uint32_t>(number));
      break;
    case fields::FIELD_TYPE_STRING:
      return std::unexpected("a list of text cannot be written");
    default:
      return std::unexpected("the field type is unknown");
  }
  MODLOCK_CHECK(fits);
  return bytes;
}

Result<fields::FieldResponse> ReadValue(const unsigned char* address, fields::FieldType type,
                                        const std::string& name) {
  std::array<unsigned char, 12> bytes{};
  if (!gameinterop::ReadNative(address, bytes.data(), Size(type))) {
    return std::unexpected("cannot read " + name);
  }
  MODLOCK_TRY(value, Decode(type, bytes.data()));
  fields::FieldResponse response;
  *response.mutable_value() = std::move(*value);
  return response;
}

Result<unsigned char*> FieldAddress(GameServices& services, void* entity,
                                    const std::string& class_name, const std::string& field,
                                    fields::FieldType type, bool list) {
  // Resolve the field's offset and check it holds the requested type.
  MODLOCK_TRY(found, services.Field(class_name, field));
  MODLOCK_CHECK(Holds(*found, type, list, class_name, field));

  // The offset belongs to class_name, so the entity must be one.
  MODLOCK_TRY(actual, gameinterop::SchemaClassOfEntity(entity, gameinterop::ReadNative));

  // The game rules are not an entity: their proxy entity points to them and
  // sends their fields, so a rules field is read and written through it.
  if (IsRulesClass(class_name) && services.Derives(*actual, "CGameRulesProxy")) {
    MODLOCK_TRY(rules, services.Rules());
    return static_cast<unsigned char*>(*rules) + found->offset;
  }
  if (IsModelClass(class_name)) {
    MODLOCK_TRY(part, ModelPart(services, entity, *actual, class_name));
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

Result<> StoreField(GameServices& services, void* entity, const std::string& class_name,
                    const std::string& field, fields::FieldType type,
                    const fields::FieldValue& value, std::string_view mod,
                    std::string_view addon) {
  // Refuse a field that names a console line or a script, then find the
  // field the value goes to.
  if (auto refused = rules::RefuseField(field); !refused.empty()) {
    return std::unexpected(std::move(refused));
  }
  MODLOCK_TRY(address, FieldAddress(services, entity, class_name, field, type, false));

  // Text goes only to a symbol field, as a pointer to an interned copy with
  // the mod's content addon in place of {addon}. A CUtlString owns its
  // characters, and the game would free a pointer it did not allocate.
  if (type == fields::FIELD_TYPE_STRING) {
    MODLOCK_TRY(found, services.Field(class_name, field));
    if (found->type == nullptr || std::string_view(found->type) != "CUtlSymbolLarge") {
      return std::unexpected(class_name + "." + field +
                             " owns its text, so only the game can write it");
    }
    if (value.value_case() != fields::FieldValue::kText) {
      return std::unexpected("the value does not fit the field type");
    }
    MODLOCK_TRY(text, Interned(value.text(), mod, addon));
    if (!TryWrite(*address, 0, text->data())) {
      return std::unexpected("cannot write " + class_name + "." + field);
    }
    return {};
  }

  // Encode the value.
  MODLOCK_TRY(bytes, Encode(type, value));

  // Write the bytes into the entity.
  if (!gameinterop::WriteNative(*address, bytes->data(), Size(type))) {
    return std::unexpected("cannot write " + class_name + "." + field);
  }
  return {};
}

Result<fields::FieldResponse> ReadEntityField(GameServices& services,
                                              const fields::ReadFieldRequest& request) {
  // Find the entity and the field's address.
  MODLOCK_TRY(entity, LiveEntity(request.entity()));
  if (Size(request.type()) == 0) {
    return std::unexpected("the field type is unknown");
  }
  MODLOCK_TRY(address, FieldAddress(services, *entity, request.class_name(), request.field(),
                                    request.type(), false));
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
