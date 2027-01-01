#pragma once

#include <array>
#include <expected>
#include <functional>
#include <optional>
#include <span>
#include <string>
#include <string_view>
#include <unordered_map>
#include <utility>
#include <vector>

#include "modlock/export.h"
#include "modlock/gameinterop/game_symbols.h"
#include "modlock/gameinterop/keyvalues.h"

namespace modlock::gameinterop {

class NativeDamage;

// WorldEntities creates, reconciles and removes entities through the native
// entity system. ResolveCalls and all operations run on the engine thread
// after world initialization.
class MODLOCK_API WorldEntities {
 public:
  // Calls binds the native entity lifecycle and resolved schema offsets. Native
  // interfaces and schema storage must outlive this engine-thread adapter.
  struct Calls {
    std::expected<void*, std::string> (*entity_system)() = nullptr;
    void* schema = nullptr;
    KeyValuesCalls key_values;
    void* (*find_class)(void* system, const char* designer_name, void* unused) = nullptr;
    void* (*create)(void*, const char*, int) = nullptr;
    void (*queue)(void*, void*, void*) = nullptr;
    void (*execute)(void*) = nullptr;
    void (*remove)(void*) = nullptr;
    void* (*definition)(int32_t, uint32_t) = nullptr;
    bool (*accept_input)(void* entity, const char* input, void* activator, void* caller,
                         void* value, int output_id, void* unknown) = nullptr;
    uint32_t (*set_transmit_state)(void* component, uint32_t flags) = nullptr;
    // The absolute-state setters Teleport calls. Move uses them rather than
    // Teleport, which on an NPC also resets its motor and animation graph.
    void (*set_origin)(void* entity, const float* position) = nullptr;
    void (*set_angles)(void* entity, const float* angles) = nullptr;
    void (*set_velocity)(void* entity, const float* velocity) = nullptr;
    // Optional teardown calls that let Kill and RemoveEntity safely tear down
    // attached abilities and hero pawns instead of leaving freed modifiers.
    // RemoveItem is intentionally not used here because it calls virtual slot
    // +0xbf0, which only exists on CCitadel_Item subclasses.
    int32_t (*find_slot)(void* table, uint16_t* slot) = nullptr;
    void (*detach_slot)(void* table, int32_t entry) = nullptr;
    void (*unequip_abilities)(void* component) = nullptr;
    void (*remove_all_abilities)(void* component) = nullptr;

    // Offsets are the schema field offsets WorldEntities reads and writes.
    struct Offsets {
      size_t team = 0;
      size_t subclass = 0;
      size_t health = 0;
      size_t max_health = 0;
      size_t body = 0;
      size_t scene_node = 0;
      size_t origin = 0;
      // The scene node's links: its owning entity, first child, next
      // sibling and parent node.
      size_t scene_owner = 0;
      size_t scene_child = 0;
      size_t scene_sibling = 0;
      size_t scene_parent = 0;
      size_t transmit = 0;
      size_t transmit_owned = 0;
      size_t owner = 0;
      size_t ability_component = 0;
      size_t abilities = 0;
      size_t thinkable_abilities = 0;
      size_t ability_slot = 0;
    };

    Offsets offsets;
  };

  explicit WorldEntities(Calls calls) : calls_(std::move(calls)) {}

  struct Target {
    std::string designer_name;
    uint32_t subclass_id;
    int32_t team;
    std::array<float, 3> position;
    std::array<float, 3> facing;
    std::array<float, 3> velocity;
    int32_t health;
    int32_t max_health;
    std::optional<uint32_t> lane;
  };

  struct Sample {
    uint32_t handle;
    Target state;
  };

  // ResolveCalls scans server for the native calls and reads the schema
  // offsets. The result stays valid while the module is loaded, so a host
  // resolves it once and builds a WorldEntities from it for each world.
  static std::expected<Calls, std::string> ResolveCalls(const ModuleImage& server,
                                                        void* schema_system);
  std::expected<std::vector<Sample>, std::string> Read() const;
  // Restore retains matching structures, replaces moving NPCs, and removes
  // structures absent from targets. FinishRestore completes their placement
  // after one native simulation frame; a later Read verifies the world.
  std::expected<void, std::string> Restore(std::span<const Target> targets);
  // FinishRestore applies recorded state once initialization has run, using
  // the native identities retained by Restore. Call on the next engine frame.
  std::expected<void, std::string> FinishRestore();

  // ClearAuthored kills interfering NPCs and removes native round objectives without
  // kill rewards. It preserves scenery and urn delivery triggers. Exact replay
  // restoration never calls this authored-world operation.
  std::expected<void, std::string> ClearAuthored(const NativeDamage& damage);
  // Remove deletes every live entity with this exact designer name through
  // UTIL_Remove, without damage, kill rewards or the console cheat gate. It
  // returns how many entities were queued for removal.
  std::expected<size_t, std::string> Remove(std::string_view designer_name);
  // Find returns the handle of every live entity with this exact designer
  // name.
  std::expected<std::vector<uint32_t>, std::string> Find(std::string_view designer_name);
  // FindByName returns the handle of every live entity with this exact name,
  // the targetname a map or a spawn key value gave it.
  std::expected<std::vector<uint32_t>, std::string> FindByName(std::string_view name);

  // Spawn adds one NPC beside the existing world through CreateEntity and
  // returns its handle. A health of zero keeps the subclass default. Call
  // FinishSpawns on the next engine frame; it reapplies placement and health
  // to spawns that are still alive.
  // Preparation is what a caller adds to an entity before it spawns, for
  // fields the game reads only while spawning. Either call may be empty.
  struct Preparation {
    // check refuses, by the schema class the entity will have, what write
    // could not add. It runs before the entity exists, since the engine stops
    // the server when it sends clients one that was removed unspawned.
    std::function<std::expected<void, std::string>(const void* schema)> check;
    // write runs on the created entity, and its failure cancels the spawn.
    std::function<std::expected<void, std::string>(void* entity)> write;
  };

  std::expected<uint32_t, std::string> Spawn(const Target& target,
                                             const Preparation& preparation = {});
  void FinishSpawns();
  // CreateEntity creates any designer name the server knows, applies
  // key_values as its spawn key values, and returns its handle. A
  // point_clientui_world_text_panel receives the client's stock layout and
  // geometry for each key it does not set. The target's subclass, team and
  // placement apply as for Spawn; its health and velocity are ignored.
  // The preparation runs as for Spawn. It refuses an ability, item or weapon, which
  // only a hero holds. It refuses a text value longer than kMaxKeyValueText:
  // the engine fails to encode a networked string of 100000 characters and
  // stops the server at the next network pack, while 65500 encodes.
  static constexpr size_t kMaxKeyValueText = 65500;
  std::expected<uint32_t, std::string> CreateEntity(const Target& target,
                                                    std::span<const EntityKeyValue> key_values,
                                                    const Preparation& preparation = {});
  // FireInput sends input to one live entity, as a map's output would, with
  // value as its parameter, absent for an input that takes none. The value
  // must have the type the input reads; the game does not convert it. The
  // activator, a handle, is the entity that caused the input. It returns
  // false when the entity is gone and an error when the activator is gone or
  // the entity refuses the input.
  std::expected<bool, std::string> FireInput(uint32_t handle, const std::string& input,
                                             const std::optional<EntityValue>& value,
                                             std::optional<uint32_t> activator = {});
  // TransmitAlways sends one live entity to every client from now on, past
  // the game's own rule, which never sends an entity without a model, such as
  // a point_clientui_dialog. It returns false when the entity is gone.
  std::expected<bool, std::string> TransmitAlways(uint32_t handle);
  // RemoveEntity deletes one live entity through UTIL_Remove without rewards.
  // It returns false when the handle no longer names one.
  std::expected<bool, std::string> RemoveEntity(uint32_t handle);
  // Exists reports whether the handle still names a live entity.
  std::expected<bool, std::string> Exists(uint32_t handle) const;
  // ForEachDescendant calls visit with the handle of each entity whose scene
  // node hangs below the live entity handle names, at any depth, such as a
  // particle parented to a model. It walks the scene graph's own child,
  // sibling and parent links in place and allocates nothing, so it may run
  // inside the engine's transmit pass. A gone entity has no descendants.
  template <typename Visit>
  void ForEachDescendant(uint32_t handle, Visit visit) const;
  // ReadNpc samples one live NPC by handle; nullopt once it is gone or dead.
  std::expected<std::optional<Sample>, std::string> ReadNpc(uint32_t handle) const;
  // Move places one live NPC through the absolute-state setters, so a mode
  // that steers its units each frame keeps their models drawn. A missing
  // position, facing or velocity stays as it is. False when the NPC is gone.
  std::expected<bool, std::string> Move(uint32_t handle,
                                        const std::optional<std::array<float, 3>>& position,
                                        const std::optional<std::array<float, 3>>& facing,
                                        const std::optional<std::array<float, 3>>& velocity);
  // SetHealth sets one live NPC's health and maximum; false when it is gone.
  std::expected<bool, std::string> SetHealth(uint32_t handle, int32_t health, int32_t max_health);
  // SubclassId is the VData subclass hash for an npc_units entry name, such as
  // "trooper_melee" or "npc_boss_tier1".
  static uint32_t SubclassId(std::string_view vdata_name);

 private:
  // HandlesWhere returns the handle of every live entity whose name, as read
  // by read, equals want.
  std::expected<std::vector<uint32_t>, std::string> HandlesWhere(
      std::string_view (*read)(void* entity), std::string_view want);
  std::expected<Sample, std::string> ReadEntity(void* entity, std::string name) const;
  // SceneNodeOf returns the scene node of the live entity handle names, or
  // null.
  void* SceneNodeOf(uint32_t handle) const;
  // NextBelow returns the scene node after node in a depth-first walk of
  // root's subtree, or null once the walk has left it. NextBelow(root, root)
  // starts the walk.
  void* NextBelow(const void* root, void* node) const;
  // OwnerOf returns the handle of the entity that owns node, if it lives.
  std::optional<uint32_t> OwnerOf(const void* node) const;
  // CheckRestored refuses a target Restore cannot place.
  std::expected<void, std::string> CheckRestored(const Target& target) const;
  // ClassOf returns the schema class of the entities with this designer name.
  // It refuses a name the server does not know, or one that names an ability,
  // which crashes the server when created alone.
  std::expected<const void*, std::string> ClassOf(const std::string& designer_name) const;
  // LaneOffset returns where an entity of a schema class that walks a lane,
  // such as a trooper's, stores it, or nullopt for a class that walks none.
  std::optional<size_t> LaneOffset(const void* schema) const;

  // Subclass is an entity's game data entry; id 0 is none.
  struct Subclass {
    uint32_t id;
    void* definition;
  };

  // SubclassOf returns the entry target names, or the one named for its class.
  std::expected<Subclass, std::string> SubclassOf(const Target& target) const;
  // Outfit gives an entity that has not spawned its subclass, team, lane and
  // placement, and what preparation writes, and returns its handle. lane is
  // where its class stores target's lane, when target has one.
  std::expected<uint32_t, std::string> Outfit(void* entity, const Target& target,
                                              const Subclass& subclass, std::optional<size_t> lane,
                                              const Preparation& preparation) const;
  // Create creates one entity, spawns it and returns it. It checks all it can
  // before the entity exists.
  std::expected<void*, std::string> Create(const Target& target,
                                           std::span<const EntityKeyValue> key_values = {},
                                           const Preparation& preparation = {});
  std::expected<void, std::string> Apply(void* entity, const Target& target) const;
  Calls calls_;
  std::vector<Sample> pending_;
  std::vector<Sample> spawned_;
  // lanes_ caches LaneOffset by schema class.
  mutable std::unordered_map<const void*, std::optional<size_t>> lanes_;
};

template <typename Visit>
void WorldEntities::ForEachDescendant(uint32_t handle, Visit visit) const {
  // Visit every node below the entity's own, skipping one whose owner is gone.
  const void* root = SceneNodeOf(handle);
  if (root == nullptr) {
    return;
  }
  for (void* node = NextBelow(root, const_cast<void*>(root)); node != nullptr;
       node = NextBelow(root, node)) {
    if (const auto child = OwnerOf(node)) {
      visit(*child);
    }
  }
}

}  // namespace modlock::gameinterop
