#include <algorithm>
#include <array>
#include <cstddef>
#include <iterator>
#include <span>
#include <string_view>
#include <type_traits>
#include <variant>
#include <vector>

#include "gameinterop/finite.h"
#include "gameinterop/live_memory.h"
#include "gameinterop/utl_vector.h"
#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/world_entities.h"

namespace modlock::gameinterop {

namespace {

// Unmade names entities the server cannot run when one is created alone: each
// reads state that only a map, a game mode, an owner or the ability that makes
// it provides, and crashes or hangs the server without it. Need says what is
// missing.
struct Unmade {
  std::string_view name;
  std::string_view need;
};

constexpr std::string_view kOwnerHero = "the hero who owns it";
constexpr std::string_view kMakerAbility = "the hero ability that makes it";
constexpr std::string_view kMapData = "game data that only its map provides";

constexpr Unmade kUnmade[] = {
    {"baseplayerpawn", "a player's controller: spawn a hero instead"},
    {"citadel_bounce_pad", kMakerAbility},
    {"citadel_capture_point", "a game mode's capture data"},
    {"citadel_deployable_preview", kMakerAbility},
    {"citadel_herotest_orbspawner", kMapData},
    {"citadel_hideout_prop_base", kOwnerHero},
    {"citadel_hideout_shootable_target_spawner", kMapData},
    {"citadel_koth_cashin", "a game mode's cash-in data"},
    {"citadel_magician_turret_object", kMakerAbility},
    {"citadel_mobile_resupply_object", kMakerAbility},
    {"citadel_multi_capture_point", "a game mode's capture data"},
    {"citadel_nano_predatory_statue", kMakerAbility},
    {"citadel_trigger_capture_zipline", "the zipline that owns it"},
    {"env_laser", "a target its map names"},
    {"func_precipitation", "a brush model from its map"},
    {"npc_familiar_helper", kOwnerHero},
    {"npc_neutral_hideout_cat", "the hideout map"},
    {"npc_neutral_hideout_rabbit", "the hideout map"},
    {"npc_player_bot_brain", "a bot player: add a bot instead"},
    {"npc_shielded_sentry", kOwnerHero},
    {"path_node", "a path track from its map"},
    {"path_node_mover", "a path track from its map"},
    {"physics_npc_solver", "an NPC and a physics object to join"},
    {"point_prefab", "a prefab map"},
    {"simple_animating_ai", kMapData},
    {"spark_shower", "a model"},
};

// UnmadeNeed returns what the entity name lacks when created alone, or an
// empty view when the server can create it.
std::string_view UnmadeNeed(std::string_view name) {
  const auto* found = std::ranges::find(kUnmade, name, &Unmade::name);
  return found == std::end(kUnmade) ? std::string_view{} : found->need;
}

// CheckText refuses a key value whose text is past the encoder's limit: once
// networked it stops the server at the next network pack.
std::expected<void, std::string> CheckText(const EntityKeyValue& pair) {
  const auto* text = std::get_if<std::string_view>(&pair.value);
  if (text && text->size() > WorldEntities::kMaxKeyValueText) {
    return std::unexpected("key value " + std::string(pair.key) + " is " +
                           std::to_string(text->size()) + " characters; at most " +
                           std::to_string(WorldEntities::kMaxKeyValueText) + " can be networked");
  }
  return {};
}

// SameInput compares a Source 2 entity input name case-insensitively in ASCII.
bool SameInput(std::string_view left, std::string_view right) {
  return std::ranges::equal(left, right, [](char a, char b) {
    const auto lower = [](char c) { return c >= 'A' && c <= 'Z' ? static_cast<char>(c + 32) : c; };
    return lower(a) == lower(b);
  });
}

// AttachedAbilityOwner returns the owning hero pawn when entity is still
// listed in that pawn's m_vecAbilities, or nullptr otherwise.
void* AttachedAbilityOwner(void* system, uint32_t handle, void* entity,
                           const WorldEntities::Calls::Offsets& offsets) {
  if (offsets.owner == 0 || offsets.ability_component == 0 || offsets.abilities == 0) {
    return nullptr;
  }
  const uint32_t owner_handle = ReadAt<uint32_t>(entity, offsets.owner);
  if (owner_handle == kInvalidEHandleIndex) {
    return nullptr;
  }
  void* owner = EntityInstance(system, owner_handle);
  if (!owner || DesignerName(owner) != "player") {
    return nullptr;
  }
  const auto vector = ReadUtlVector<uint32_t>(
      static_cast<const uint8_t*>(owner) + offsets.ability_component + offsets.abilities,
      kMaxAbilities);
  if (!vector) {
    return nullptr;
  }
  const std::span<const uint32_t> handles(vector->data, vector->count);
  return std::ranges::find(handles, handle) != handles.end() ? owner : nullptr;
}

// kSlotTableOffset is where CCitadelAbilityComponent keeps its slot table,
// which find-slot and detach-slot take. The table has no schema.
constexpr size_t kSlotTableOffset = 0x30;

// DropHandle removes handle from the UtlVector at address, which vector was
// read from.
void DropHandle(void* address, UtlVector<uint32_t> vector, uint32_t handle) {
  const std::span handles(vector.data, vector.count);
  const auto found = std::ranges::find(handles, handle);
  if (found == handles.end()) {
    return;
  }
  std::shift_left(found, handles.end(), 1);
  WriteAt(address, offsetof(UtlVector<uint32_t>, count), vector.count - 1);
}

// DestroyAttachedAbility detaches entity from its owning hero's slot table and
// ability vectors, replicates the change, and queues UTIL_Remove. We do not
// call ability.remove-item because RemoveItem calls virtual slot +0xbf0, which
// only exists on CCitadel_Item subclasses; on hero abilities that slot lands on
// the secondary +0x4b0 base's deleting destructor thunk and crashes the server.
std::expected<bool, std::string> DestroyAttachedAbility(void* owner, uint32_t handle, void* entity,
                                                        const WorldEntities::Calls& calls) {
  const auto& offsets = calls.offsets;
  if (!calls.find_slot || !calls.detach_slot || offsets.ability_component == 0 ||
      offsets.abilities == 0 || offsets.ability_slot == 0) {
    return std::unexpected(std::string(DesignerName(entity)) +
                           " is attached to a hero; destroying it directly crashes the server");
  }
  auto* component = static_cast<uint8_t*>(owner) + offsets.ability_component;
  const std::array<size_t, 2> vector_offsets = {offsets.abilities, offsets.thinkable_abilities};
  std::array<UtlVector<uint32_t>, 2> vectors{};
  for (size_t i = 0; i < vector_offsets.size(); ++i) {
    if (vector_offsets[i] == 0) {
      continue;
    }
    auto vector = ReadUtlVector<uint32_t>(component + vector_offsets[i], kMaxAbilities);
    if (!vector) {
      return std::unexpected("native ability vector is invalid");
    }
    vectors[i] = *vector;
  }
  if (!CanNotifyEntityStateChanged(owner)) {
    return std::unexpected("native ability removal could not be replicated");
  }
  uint16_t slot = ReadAt<uint16_t>(entity, offsets.ability_slot);
  const int32_t entry = calls.find_slot(component + kSlotTableOffset, &slot);
  if (entry >= 0) {
    calls.detach_slot(component + kSlotTableOffset, entry);
  }
  for (size_t i = 0; i < vector_offsets.size(); ++i) {
    if (vector_offsets[i] == 0) {
      continue;
    }
    DropHandle(component + vector_offsets[i], vectors[i], handle);
  }
  (void)NotifyEntityStateChanged(owner);
  calls.remove(entity);
  return true;
}

// RemoveHeroPawn runs clearhero's teardown (unequip, then UTIL_Remove every
// ability and empty the component vectors) before removing the pawn itself in
// the same frame, so neither modifiers nor clients keep dangling children.
std::expected<bool, std::string> RemoveHeroPawn(void* entity, const WorldEntities::Calls& calls) {
  if (!calls.unequip_abilities || !calls.remove_all_abilities ||
      calls.offsets.ability_component == 0) {
    return std::unexpected("cannot remove a hero pawn without the ability teardown signatures");
  }
  void* component = static_cast<uint8_t*>(entity) + calls.offsets.ability_component;
  calls.unequip_abilities(component);
  calls.remove_all_abilities(component);
  calls.remove(entity);
  return true;
}

}  // namespace

std::expected<size_t, std::string> WorldEntities::Remove(std::string_view designer_name) {
  // Resolve the entity system.
  auto system = calls_.entity_system();
  if (!system) {
    return std::unexpected(system.error());
  }

  // UTIL_Remove defers deletion, so the instance snapshot stays valid.
  size_t removed = 0;
  for (void* entity : EntityInstances(*system)) {
    if (DesignerName(entity) != designer_name) {
      continue;
    }
    if (const auto handle = ReferenceHandleOf(entity)) {
      if (void* owner = AttachedAbilityOwner(*system, *handle, entity, calls_.offsets)) {
        auto done = DestroyAttachedAbility(owner, *handle, entity, calls_);
        if (!done) {
          return std::unexpected(done.error());
        }
        if (*done) {
          ++removed;
        }
        continue;
      }
    }
    if (designer_name == "player") {
      auto done = RemoveHeroPawn(entity, calls_);
      if (!done) {
        return std::unexpected(done.error());
      }
      if (*done) {
        ++removed;
      }
      continue;
    }
    calls_.remove(entity);
    ++removed;
  }
  return removed;
}

std::expected<std::vector<uint32_t>, std::string> WorldEntities::HandlesWhere(
    std::string_view (*read)(void* entity), std::string_view want) {
  // Resolve the entity system.
  auto system = calls_.entity_system();
  if (!system) {
    return std::unexpected(system.error());
  }

  // Collect the handle of every entity with the name.
  std::vector<uint32_t> found;
  for (void* entity : EntityInstances(*system)) {
    if (read(entity) != want) {
      continue;
    }
    if (auto handle = ReferenceHandleOf(entity)) {
      found.push_back(*handle);
    }
  }
  return found;
}

std::expected<std::vector<uint32_t>, std::string> WorldEntities::Find(
    std::string_view designer_name) {
  return HandlesWhere(DesignerName, designer_name);
}

std::expected<std::vector<uint32_t>, std::string> WorldEntities::FindByName(std::string_view name) {
  // Every unnamed entity reads as empty, which names nothing.
  if (name.empty()) {
    return std::vector<uint32_t>{};
  }
  return HandlesWhere(EntityName, name);
}

uint32_t WorldEntities::SubclassId(std::string_view vdata_name) {
  return MakeMemberName(vdata_name).hash;
}

std::expected<uint32_t, std::string> WorldEntities::Spawn(const Target& target,
                                                          const Preparation& preparation) {
  // Create the NPC with valid health.
  if (target.health < 0 || target.max_health < target.health) {
    return std::unexpected("NPC health is invalid");
  }
  auto handle = CreateEntity(target, {}, preparation);
  if (!handle) {
    return std::unexpected(handle.error());
  }

  // A spawn that fails after creation is removed, so no untracked NPC remains.
  auto system = calls_.entity_system();
  if (!system) {
    return std::unexpected(system.error());
  }
  void* entity = EntityInstance(*system, *handle);
  if (!entity) {
    return std::unexpected(target.designer_name + " did not survive its spawn");
  }
  if (auto applied = Apply(entity, target); !applied) {
    calls_.remove(entity);
    return std::unexpected(applied.error());
  }
  spawned_.push_back({*handle, target});
  return *handle;
}

std::expected<const void*, std::string> WorldEntities::ClassOf(
    const std::string& designer_name) const {
  // Find the schema class of the entities with this name.
  const auto system = calls_.entity_system();
  if (!system) {
    return std::unexpected(system.error());
  }
  void* entity_class = calls_.find_class(*system, designer_name.c_str(), nullptr);
  if (!entity_class) {
    return std::unexpected("the server has no entity " + designer_name);
  }
  const auto schema = SchemaClassOfEntityClass(entity_class, ReadLive);
  if (!schema) {
    return std::unexpected(schema.error());
  }

  // A hero holds its abilities, items and weapons. One created alone crashes
  // the server once it is removed or thinks.
  if (SchemaClassDerivesFrom(*schema, "CCitadelBaseAbility")) {
    return std::unexpected(designer_name +
                           " is an ability, which only a hero holds: give it with GiveItem or "
                           "ReplaceAbility");
  }
  return *schema;
}

std::expected<uint32_t, std::string> WorldEntities::CreateEntity(
    const Target& target, std::span<const EntityKeyValue> key_values,
    const Preparation& preparation) {
  // Refuse an unnamed or misplaced entity, one whose text cannot be networked,
  // and one that crashes the server when created alone, before it exists.
  if (target.designer_name.empty()) {
    return std::unexpected("an entity needs a designer name");
  }
  if (!AllFinite(target.position) || !AllFinite(target.facing)) {
    return std::unexpected("entity placement is nonfinite");
  }
  for (const auto& pair : key_values) {
    if (auto checked = CheckText(pair); !checked) {
      return std::unexpected(checked.error());
    }
  }
  if (const auto need = UnmadeNeed(target.designer_name); !need.empty()) {
    return std::unexpected(target.designer_name +
                           " crashes the server when created alone: it needs " + std::string(need));
  }

  // Create it and read its handle.
  auto created = Create(target, key_values, preparation);
  if (!created) {
    return std::unexpected(created.error());
  }
  const auto handle = ReferenceHandleOf(*created);
  if (!handle) {
    calls_.remove(*created);
    return std::unexpected("created entity identity is absent");
  }
  return *handle;
}

std::expected<bool, std::string> WorldEntities::FireInput(uint32_t handle, const std::string& input,
                                                          const std::optional<EntityValue>& value,
                                                          std::optional<uint32_t> activator) {
  // Find the entity and its activator.
  auto system = calls_.entity_system();
  if (!system) {
    return std::unexpected(system.error());
  }
  void* entity = EntityInstance(*system, handle);
  if (!entity) {
    return false;
  }
  if (SameInput(input, "Kill") || SameInput(input, "KillHierarchy")) {
    if (void* owner = AttachedAbilityOwner(*system, handle, entity, calls_.offsets)) {
      return DestroyAttachedAbility(owner, handle, entity, calls_);
    }
  }
  void* cause = nullptr;
  if (activator) {
    cause = EntityInstance(*system, *activator);
    if (!cause) {
      return std::unexpected("the input's activator is gone");
    }
  }

  // The variant borrows a vector from value and text from a terminated copy.
  Variant variant;
  std::string text;
  if (value) {
    std::visit(
        [&]<typename T>(const T& held) {
          if constexpr (std::is_same_v<T, bool>) {
            variant.boolean = held;
            variant.type = VariantType::kBoolean;
          } else if constexpr (std::is_same_v<T, int>) {
            variant.int32 = held;
            variant.type = VariantType::kInt32;
          } else if constexpr (std::is_same_v<T, float>) {
            variant.float32 = held;
            variant.type = VariantType::kFloat32;
          } else if constexpr (std::is_same_v<T, std::string_view>) {
            text = held;
            variant.pointer = text.c_str();
            variant.type = VariantType::kCString;
          } else if constexpr (std::is_same_v<T, KeyValueColor>) {
            variant.color = held;
            variant.type = VariantType::kColor32;
          } else {
            variant.pointer = &held;
            variant.type = VariantType::kVector;
          }
        },
        *value);
  }
  if (!calls_.accept_input(entity, input.c_str(), cause, nullptr, &variant, 0, nullptr)) {
    return std::unexpected(std::string(DesignerName(entity)) + " has no input " + input);
  }
  return true;
}

std::expected<bool, std::string> WorldEntities::TransmitAlways(uint32_t handle) {
  // kTransmitAlways is the transmit state that sends an entity to every
  // client.
  constexpr uint32_t kTransmitAlways = 4;
  auto system = calls_.entity_system();
  if (!system) {
    return std::unexpected(system.error());
  }
  void* entity = EntityInstance(*system, handle);
  if (!entity) {
    return false;
  }

  // While its owned counter is nonzero, the game keeps the state set here
  // instead of asking the entity again.
  void* component = static_cast<unsigned char*>(entity) + calls_.offsets.transmit;
  const auto owned = ReadAt<uint8_t>(component, calls_.offsets.transmit_owned);
  if (owned == 0) {
    WriteAt(component, calls_.offsets.transmit_owned, uint8_t{1});
  }
  calls_.set_transmit_state(component, kTransmitAlways);
  return true;
}

std::expected<bool, std::string> WorldEntities::RemoveEntity(uint32_t handle) {
  // Remove the entity if it still exists.
  auto system = calls_.entity_system();
  if (!system) {
    return std::unexpected(system.error());
  }
  void* entity = EntityInstance(*system, handle);
  if (!entity) {
    return false;
  }
  if (void* owner = AttachedAbilityOwner(*system, handle, entity, calls_.offsets)) {
    return DestroyAttachedAbility(owner, handle, entity, calls_);
  }
  if (DesignerName(entity) == "player") {
    return RemoveHeroPawn(entity, calls_);
  }
  calls_.remove(entity);
  return true;
}

void WorldEntities::FinishSpawns() {
  auto system = calls_.entity_system();
  if (!system) {
    return;
  }
  for (const auto& sample : spawned_) {
    // Reapply each spawn's state.
    void* entity = EntityInstance(*system, sample.handle);
    if (!entity) {
      continue;
    }

    // A spawn killed on its first frame stays dead.
    auto live = ReadEntity(entity, std::string(DesignerName(entity)));
    if (!live || live->state.health <= 0) {
      continue;
    }
    (void)Apply(entity, sample.state);
  }
  spawned_.clear();
}

}  // namespace modlock::gameinterop
