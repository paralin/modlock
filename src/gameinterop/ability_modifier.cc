#include "modlock/gameinterop/ability_modifier.h"

#include <algorithm>
#include <cstring>

#include "modlock/gameinterop/keyvalues.h"
#include "utl_vector.h"

namespace modlock::gameinterop {

std::expected<AbilityModifier::Calls, std::string> AbilityModifier::ResolveCalls(
    const ModuleImage& server, void* schema) {
  // Deadworks NativeAbility and CModifierProperty provide the native call
  // contract.
  auto lookup = ResolveSignature(server, "vdata.lookup-by-hash");
  auto add = ResolveSignature(server, "modifier.add");
  if (!lookup) {
    return std::unexpected(lookup.error());
  }
  if (!add) {
    return std::unexpected(add.error());
  }
  auto calls = ResolveCalls(reinterpret_cast<AbilityDefinitions::Lookup>(*lookup),
                            reinterpret_cast<AddModifier>(*add), schema);
  if (!calls) {
    return std::unexpected(calls.error());
  }

  // One-shot attachments still work without the cleanup call. A hold requires
  // it before changing a duration or attaching an endless modifier.
  if (auto remove = ResolveSignature(server, "modifier.remove")) {
    calls->remove = reinterpret_cast<RemoveModifier>(*remove);
  }
  return calls;
}

std::expected<AbilityModifier::Calls, std::string> AbilityModifier::ResolveCalls(
    AbilityDefinitions::Lookup lookup, AddModifier add, void* schema) {
  // Require both native calls before reading the schema.
  if (!lookup || !add) {
    return std::unexpected("modifier calls unavailable");
  }

  // Find the modifier property and life-state layout, then the modifiers' scope.
  const auto property = SchemaFieldOf(schema, "server.dll", "CBaseEntity", "m_pModifierProp");
  const auto life_state = SchemaFieldOf(schema, "server.dll", "CBaseEntity", "m_lifeState");
  const auto modifiers = SchemaFieldOf(schema, "server.dll", "CModifierProperty", "m_vecModifiers");
  const auto predicted =
      SchemaFieldOf(schema, "server.dll", "CModifierProperty", "m_bPredictedOwner");
  const auto lifetime = SchemaFieldOf(schema, "server.dll", "CModifierVData", "m_flDuration");
  if (!property || !life_state || !modifiers || !predicted || !lifetime) {
    return std::unexpected("modifier property schema unavailable");
  }
  const auto scope = AbilityDefinitions::ScopeValue(schema, AbilityDefinitions::Scope::kModifiers);
  if (!scope) {
    return std::unexpected(scope.error());
  }
  return Calls{
      .lookup = lookup,
      .add = add,
      .scope = *scope,
      .duration = lifetime->offset,
      .property = property->offset,
      .modifiers = modifiers->offset,
      .predicted = predicted->offset,
      .life_state = life_state->offset,
  };
}

std::expected<AbilityModifier, std::string> AbilityModifier::Resolve(const ModuleImage& server,
                                                                     void* schema,
                                                                     std::string_view key,
                                                                     float duration) {
  auto calls = ResolveCalls(server, schema);
  if (!calls) {
    return std::unexpected(calls.error());
  }
  return Resolve(*calls, key, duration);
}

std::expected<AbilityModifier, std::string> AbilityModifier::Resolve(
    AbilityDefinitions::Lookup lookup, AddModifier add, void* schema, std::string_view key,
    float duration) {
  auto calls = ResolveCalls(lookup, add, schema);
  if (!calls) {
    return std::unexpected(calls.error());
  }
  return Resolve(*calls, key, duration);
}

std::expected<AbilityModifier, std::string> AbilityModifier::Resolve(const Calls& calls,
                                                                     std::string_view key,
                                                                     float duration) {
  // Require the definition lookup and attachment call.
  if (!calls.lookup || !calls.add) {
    return std::unexpected("modifier calls unavailable");
  }

  // Find the modifier's definition, which belongs to the loaded world.
  auto* definition =
      static_cast<unsigned char*>(calls.lookup(calls.scope, MakeMemberName(key).hash));
  if (!definition) {
    return std::unexpected("modifier definition " + std::string(key) + " unavailable");
  }

  // Swap in the duration, keeping the original to restore.
  AbilityModifier modifier;
  std::memcpy(&modifier.previous_, definition + calls.duration, sizeof(modifier.previous_));
  std::memcpy(definition + calls.duration, &duration, sizeof(duration));

  // Record the call, parent ability subclass (when embedded) and offsets.
  modifier.add_ = calls.add;
  modifier.remove_ = calls.remove;

  // AddModifier copies the definition's subclass at +0xc to the instance's
  // +0x18. Native removal matches that ID, including aliases of an embedded key.
  std::memcpy(&modifier.subclass_, definition + 0xc, sizeof(modifier.subclass_));
  modifier.definition_ = definition;
  if (const auto slash = key.find('/'); slash != std::string_view::npos && slash > 0) {
    modifier.ability_subclass_ = MakeMemberName(key.substr(0, slash)).hash;
  }

  // Keep the schema offsets used by attachment and cleanup.
  modifier.duration_ = calls.duration;
  modifier.property_ = calls.property;
  modifier.modifiers_ = calls.modifiers;
  modifier.predicted_ = calls.predicted;
  modifier.life_state_ = calls.life_state;
  return modifier;
}

std::expected<void, std::string> AbilityModifier::Attach(PawnObserver& observer, int32_t slot,
                                                         uint32_t ability) const {
  // The pawn must own the source ability; the modifier reads its values.
  auto* pawn = LivePawn(observer, slot);
  auto owned = observer.CurrentAbilitiesForSlot(slot);
  if (!pawn || !owned) {
    return std::unexpected("modifier pawn unavailable");
  }
  const auto source = std::ranges::find(*owned, ability, &PawnObserver::Ability::subclass_id);
  if (source == owned->end()) {
    return std::unexpected("modifier source ability unavailable");
  }
  return AttachEntity(pawn, source->handle);
}

std::expected<bool, std::string> AbilityModifier::Attached(PawnObserver& observer,
                                                           int32_t slot) const {
  auto* pawn = LivePawn(observer, slot);
  if (!pawn) {
    return std::unexpected("modifier pawn unavailable");
  }
  return AttachedToEntity(pawn);
}

std::expected<void, std::string> AbilityModifier::AttachEntity(void* entity,
                                                               uint32_t ability_handle) const {
  // Require a living entity with a modifier property.
  if (!EntityAlive(entity)) {
    return std::unexpected("the entity is not alive");
  }
  auto property = EntityProperty(entity);
  if (!property) {
    return std::unexpected(property.error());
  }

  // AddModifier replicates only from a predicted owner, so mark the property
  // predicted around the call. Its fourth argument is the ability subclass the
  // modifier reads values from: the parent ability's hash for an embedded
  // modifier, or 0, which makes the engine take the source ability's own
  // m_nSubclassID.
  const auto predicted = (*property)[predicted_];
  (*property)[predicted_] = 1;
  void* attached =
      add_(*property, entity, ability_handle, ability_subclass_, definition_, nullptr, nullptr);
  (*property)[predicted_] = predicted;
  if (!attached) {
    return std::unexpected("modifier was not attached");
  }
  return {};
}

std::expected<bool, std::string> AbilityModifier::AttachedToEntity(const void* entity) const {
  auto property = EntityProperty(entity);
  if (!property) {
    return std::unexpected(property.error());
  }
  return HasDefinition(*property);
}

std::expected<void, std::string> AbilityModifier::RemoveFromEntity(void* entity) const {
  // Require the native cleanup call and the entity's modifier property.
  if (!remove_) {
    return std::unexpected("native modifier removal unavailable");
  }
  auto property = EntityProperty(entity);
  if (!property) {
    return std::unexpected(property.error());
  }

  // Match modifier_remove: no caster filter, reason 6. A missing modifier is
  // already removed, so the native false result needs no retry.
  static_cast<void>(remove_(*property, subclass_, nullptr, 6));
  return {};
}

bool AbilityModifier::EntityAlive(const void* entity) const {
  if (!entity) {
    return false;
  }
  uint8_t life_state = 1;
  std::memcpy(&life_state, static_cast<const unsigned char*>(entity) + life_state_,
              sizeof(life_state));
  return life_state == 0;
}

void AbilityModifier::Restore() const {
  std::memcpy(definition_ + duration_, &previous_, sizeof(previous_));
}

void* AbilityModifier::LivePawn(PawnObserver& observer, int32_t slot) {
  const auto sample = observer.Observe(slot);
  if (!sample || sample->health <= 0) {
    return nullptr;
  }
  return observer.PawnForSlot(slot);
}

std::expected<unsigned char*, std::string> AbilityModifier::EntityProperty(
    const void* entity) const {
  // An absent entity has no property to read.
  if (!entity) {
    return std::unexpected("the entity has no modifiers");
  }
  unsigned char* property = nullptr;
  std::memcpy(&property, static_cast<const unsigned char*>(entity) + property_, sizeof(property));
  if (!property) {
    return std::unexpected("the entity has no modifiers");
  }
  return property;
}

std::expected<bool, std::string> AbilityModifier::HasDefinition(
    const unsigned char* property) const {
  // The vector is a CUtlVector of modifier pointers.
  const auto rows = ReadUtlVector<unsigned char*>(property + modifiers_, kMaxModifiers);
  if (!rows) {
    return std::unexpected("modifier vector is invalid");
  }

  // Look for this definition among the modifiers.
  for (int32_t index = 0; index < rows->count; ++index) {
    if (!rows->data[index]) {
      continue;
    }
    // CBaseModifier's definition pointer is at +0x10, as in Deadworks
    // CBaseModifier.
    void* current = nullptr;
    std::memcpy(&current, rows->data[index] + 0x10, sizeof(current));
    if (current == definition_) {
      return true;
    }
  }
  return false;
}

}  // namespace modlock::gameinterop
