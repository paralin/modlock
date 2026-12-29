#pragma once

#include <google/protobuf/repeated_field.h>

#include <array>
#include <cstdint>
#include <expected>
#include <functional>
#include <map>
#include <memory>
#include <optional>
#include <set>
#include <string>
#include <string_view>
#include <utility>
#include <variant>
#include <vector>

#include "modlock/engine_host.h"
#include "modlock/gameinterop/transmit_hook.h"
#include "modlock/gameinterop/world_entities.h"
#include "modlock/render/world_effect_seam.h"
#include "modlock/render/world_text_seam.h"
#include "src/geometry/geometry.pb.h"
#include "src/wasm/entities/entities.pb.h"
#include "src/wasm/fields/fields.pb.h"
#include "src/wasm/npcs/npcs.pb.h"
#include "src/wasm/objects/objects.pb.h"
#include "src/wasm/players/players.pb.h"
#include "src/wasm/wasm.pb.h"
#include "wasm/core/hook_sources.h"
#include "wasm/core/lifetime.h"
#include "wasm/core/module.h"
#include "wasm/host_service.gen.h"
#include "wasm/world/visibility.h"

namespace modlock::wasm {

class GameServices;

// World is what a mod placed in the loaded world and who may see it: its
// models, text, particles, fog, units, pickups and other entities, the bots it
// added, and their audiences. One table holds every entity by the handle its
// create call answered, and moving, removing and hiding one read that table
// whichever call placed it. World builds the world's entity operations on
// first use and lends them to the other modules as their WorldSource. Clear
// and WorldEnding remove everything the mod placed, so a stopped or reloaded
// mod leaves nothing behind, and the transmit hook reads the audiences through
// its TransmitSource while the world lives.
class World final : public Module, public WorldSource, private TransmitSource, public WorldCalls {
 public:
  // services and engine outlive the world; the host owns the engine.
  World(GameServices& services, EngineHost* engine);
  ~World();

  World(const World&) = delete;
  World& operator=(const World&) = delete;

  // Entities returns this world's entity operations, building them on first
  // use.
  std::expected<gameinterop::WorldEntities*, std::string> Entities() override;

  // Loaded returns the world's entity operations when they are built, or
  // null, for a release that has nothing to undo in a world never touched.
  gameinterop::WorldEntities* Loaded() { return entities_ ? &*entities_ : nullptr; }

  // StartContentAddon names the mod that starts, by slug, and its content
  // addon, which CreateEntity writes in place of {addon} in a text key value,
  // and CreateModel and CreateParticle in a resource path, so a world panel
  // names its layout as file://{resources}/layout/{addon}/panel.xml and a model
  // its resource as models/{addon}/pawn.vmdl.
  void StartContentAddon(std::string mod, std::string addon) {
    mod_ = std::move(mod);
    addon_ = std::move(addon);
  }

  // OnWarning has warn hear each line for the mod's log about a call the world
  // answered only in part.
  void OnWarning(std::function<void(std::string_view)> warn) { warn_ = std::move(warn); }

  // Mod returns the running mod's slug.
  const std::string& Mod() const { return mod_; }

  // Addon returns the running mod's content addon.
  const std::string& Addon() const { return addon_; }

  // WithAddon returns text with the mod's content addon in place of each
  // {addon}.
  std::string WithAddon(std::string text) const;

  // Departing reports whether a bot the mod removed still holds its slot.
  // The engine finishes the disconnect of a client it is processing after
  // the call returns, so the slot can stay held for a moment.
  bool Departing();

  // The object calls. Those that move, show and remove an object are
  // deprecated: they do what the entity calls do, on an object alone.
  std::expected<objects::ObjectResponse, std::string> CreateModel(
      const objects::ModelOptions& request) override;
  std::expected<objects::ObjectResponse, std::string> CreateText(
      const objects::TextOptions& request) override;
  std::expected<objects::ObjectResponse, std::string> CreateParticle(
      const objects::ParticleOptions& request) override;
  std::expected<objects::ObjectResponse, std::string> CreateFog(
      const objects::FogOptions& request) override;
  std::expected<void, std::string> MoveObject(const objects::MoveObjectRequest& request) override;
  std::expected<void, std::string> SetText(const objects::SetTextRequest& request) override;
  std::expected<void, std::string> SetObjectHidden(
      const objects::SetObjectHiddenRequest& request) override;
  std::expected<void, std::string> ShowObjectOnlyTo(
      const objects::ShowObjectOnlyToRequest& request) override;
  std::expected<void, std::string> ShowObjectToAll(const objects::ObjectRequest& request) override;
  std::expected<void, std::string> RemoveObject(const objects::ObjectRequest& request) override;
  std::expected<entities::EntityResponse, std::string> ObjectEntity(
      const objects::ObjectRequest& request) override;

  // The bot calls.
  std::expected<players::BotResponse, std::string> AddBot(
      const players::BotOptions& request) override;
  std::expected<void, std::string> RemoveBot(const players::PlayerRequest& request) override;

  // Precache loads heroes and resources before the mod places them.
  std::expected<void, std::string> Precache(const PrecacheOptions& request) override;

  // The entity calls.
  std::expected<entities::EntityResponse, std::string> CreateEntity(
      const entities::EntityOptions& request) override;
  std::expected<entities::AliveResponse, std::string> FireInput(
      const entities::FireInputRequest& request) override;
  std::expected<entities::AliveResponse, std::string> RemoveEntity(
      const entities::EntityRequest& request) override;
  std::expected<void, std::string> SetEntityHidden(
      const entities::SetEntityHiddenRequest& request) override;
  std::expected<void, std::string> ShowEntityOnlyTo(
      const entities::ShowEntityOnlyToRequest& request) override;
  std::expected<void, std::string> ShowEntityToAll(const entities::EntityRequest& request) override;
  std::expected<void, std::string> MoveEntity(const entities::MoveEntityRequest& request) override;
  std::expected<entities::MoveEntitiesResponse, std::string> MoveEntities(
      const entities::MoveEntitiesRequest& request) override;
  std::expected<void, std::string> PushEntity(const entities::PushEntityRequest& request) override;
  std::expected<entities::EntitiesResponse, std::string> FindEntities(
      const entities::FindEntitiesRequest& request) override;
  std::expected<entities::EntitiesResponse, std::string> FindEntitiesByName(
      const entities::FindEntitiesByNameRequest& request) override;
  std::expected<entities::CountResponse, std::string> RemoveEntities(
      const entities::RemoveEntitiesRequest& request) override;
  std::expected<void, std::string> ClearMap() override;

  // The unit and pickup calls. MoveNpc, RemoveNpc and RemovePickup are
  // deprecated: they do what MoveEntity and RemoveEntity do.
  std::expected<npcs::NpcResponse, std::string> SpawnNpc(const npcs::NpcOptions& request) override;
  std::expected<npcs::NpcStateResponse, std::string> ReadNpc(
      const npcs::NpcRequest& request) override;
  std::expected<entities::AliveResponse, std::string> MoveNpc(
      const npcs::MoveNpcRequest& request) override;
  std::expected<entities::AliveResponse, std::string> SetNpcHealth(
      const npcs::SetNpcHealthRequest& request) override;
  std::expected<entities::AliveResponse, std::string> RemoveNpc(
      const npcs::NpcRequest& request) override;
  std::expected<entities::PickupResponse, std::string> CreatePickup(
      const entities::CreatePickupRequest& request) override;
  std::expected<entities::AliveResponse, std::string> PickupPresent(
      const entities::PickupRequest& request) override;
  std::expected<entities::AliveResponse, std::string> RemovePickup(
      const entities::PickupRequest& request) override;

  // Frame drops the limits of gone entities, releases ended effects and
  // finishes the units spawned this frame together.
  void Frame() override;

  // AfterWorldEnding forgets the world's entities and effects after the held
  // state has removed what the mod placed.
  void AfterWorldEnding() override;

  // AfterLeave forgets what the slot's player was shown or kept from.
  void AfterLeave(int32_t slot) override;

  // AfterClear drops visibility after the held state has removed what the mod
  // placed and restored rescaled entities.
  void AfterClear() override;

 private:
  // Plain is an entity from CreateEntity or CreatePickup, which a teleport
  // moves, and Unit is one from SpawnNpc, which moves without one.
  struct Plain {};

  struct Unit {};

  // Effect is a model, a particle or a fog box, and Label is a text. Each
  // moves and goes through the wrapper that owns its entity.
  using Effect = std::unique_ptr<render::WorldEffect>;
  using Label = std::unique_ptr<render::WorldTextEntity>;

  // Placed is one entity the mod created, by its kind.
  using Placed = std::variant<Plain, Unit, Effect, Label>;

  // Pose is where a move puts an entity; a part it leaves out stays.
  struct Pose {
    std::optional<geometry::Vec3> position;
    std::optional<geometry::EulerAngles> facing;
    std::optional<std::array<float, 3>> velocity;
  };

  // DropNonfinite takes out of pose each part that holds NaN or infinity, which
  // the engine would take as a place, and returns the names of those parts.
  static std::vector<std::string_view> DropNonfinite(Pose& pose);

  // WarnDropped tells the mod which parts of a move call left out, once for
  // each call and part while the mod runs, since a mod may move every frame.
  void WarnDropped(std::string_view call, const std::vector<std::string_view>& parts);

  // kSetScale is the input that rescales an entity.
  static constexpr char kSetScale[] = "SetAbsScale";

  // TeamFull says that team has no room for a bot, or nothing when it has or
  // the count is unknown. The game refuses such a bot without giving a reason.
  std::optional<std::string> TeamFull(int32_t team);

  // Alive answers whether the entity a call acted on is still there.
  static std::expected<entities::AliveResponse, std::string> Alive(
      const std::expected<bool, std::string>& alive);

  // Withhold removes from set the entities the mod keeps from set's player.
  void Withhold(gameinterop::TransmitSet& set, const Sources<CameraSource>& cameras) override;

  // Keep stores the object a wrapper created under its entity's handle, and
  // fails when the entity did not survive its spawn.
  template <typename Wrapper>
  std::expected<objects::ObjectResponse, std::string> Keep(std::unique_ptr<Wrapper> object);

  // Object returns the object under handle: a model, particle, fog box or
  // text.
  std::expected<Placed*, std::string> Object(uint32_t handle);

  // Move puts the entity under handle at pose, in the way its kind moves. It
  // reports whether the entity was live. Any live entity moves, so a mod can
  // place a projectile or a hero.
  std::expected<bool, std::string> Move(uint32_t handle, const Pose& pose);

  // MoveUnit moves the unit under handle without the teleport that would
  // reset its animation.
  std::expected<bool, std::string> MoveUnit(uint32_t handle, const Pose& pose);

  // Remove takes the mod's entity under handle out of the world, and reports
  // whether it was live. Its limits hold while the engine retires it.
  std::expected<bool, std::string> Remove(uint32_t handle);

  // Discard removes a placed entity from the world and reports whether it was
  // live.
  std::expected<bool, std::string> Discard(uint32_t handle, Placed& placed);

  // SetHidden hides the mod's entity under handle from the player in slot, or
  // shows it again.
  std::expected<void, std::string> SetHidden(uint32_t handle, int32_t slot, bool hidden);

  // ShowOnlyTo sends the mod's entity under handle only to players.
  std::expected<void, std::string> ShowOnlyTo(
      uint32_t handle, const google::protobuf::RepeatedField<int32_t>& players);

  // ShowToAll sends the mod's entity under handle to every player again.
  std::expected<void, std::string> ShowToAll(uint32_t handle);

  // Limit readies the transmit pass to withhold entities and what is parented
  // to them.
  std::expected<void, std::string> Limit();

  // WriteBeforeSpawn returns the preparation that stores fields on an entity
  // the world creates, before it spawns and is networked. fields must outlive
  // the creation.
  gameinterop::WorldEntities::Preparation WriteBeforeSpawn(
      const google::protobuf::RepeatedPtrField<fields::FieldWrite>& fields);

  // RecordScale notes the scale of an entity the mod did not create before
  // the mod's first rescale of it, for Clear to put back.
  void RecordScale(uint32_t entity);

  // Depart records that the bot in slot was disconnected.
  void Depart(int32_t slot);

  // DisconnectBot disconnects one bot the mod added and records its departure.
  void DisconnectBot(int32_t slot);

  GameServices& services_;
  EngineHost* engine_;
  // mod_ is the running mod's slug, and addon_ its content addon.
  std::string mod_;
  std::string addon_;
  // warn_ writes a line to the mod's log, and warned_ holds the lines it wrote.
  std::function<void(std::string_view)> warn_;
  Single<std::set<std::string>, WorldLife{.world_ending = kKeep, .clear = kDrop}> warned_{*this};
  // entities_ creates and steers entities in the loaded world, built on first
  // use and dropped with the world.
  std::optional<gameinterop::WorldEntities> entities_;
  // fog_ is the world's fog controller, which the fog boxes need; it is
  // declared before placed_ so placed_ removes fog boxes before fog_ goes.
  Single<std::unique_ptr<render::WorldEffect>, WorldLife{.world_ending = kUndo, .clear = kUndo}>
      fog_{*this, [](std::unique_ptr<render::WorldEffect>& fog) {
             if (fog) {
               fog->Remove();
             }
           }};
  // placed_ is every entity the mod created, by the handle its create call
  // answered. A text the game had to build again keeps that number, though
  // its entity has a new handle.
  PerEntity<Placed, WorldLife{.world_ending = kUndo, .clear = kUndo}> placed_{
      *this,
      [this](uint32_t handle, Placed& placed) { static_cast<void>(Discard(handle, placed)); }};
  // visibility_ is who receives the mod's entities.
  Visibility visibility_;
  // spawned_ is true until the units' placement finishes.
  bool spawned_ = false;
  // scaled_ maps each entity the mod rescaled but did not create, such as a
  // hero, to the scale it had before the mod's first SetAbsScale; Clear puts
  // it back, so the next mod in the game starts from the game's own sizes.
  PerEntity<float, WorldLife{.world_ending = kDrop, .clear = kUndo}> scaled_{
      *this, [this](uint32_t entity, float& scale) {
        if (entities_) {
          static_cast<void>(entities_->FireInput(entity, kSetScale, gameinterop::EntityValue{scale},
                                                 std::nullopt));
        }
      }};
  // departing_ maps each removed bot's slot to its connection generation
  // until the slot empties or another connection takes it. Declared before
  // bots_ so bots_'s undo can record departures.
  PerSlot<uint32_t, SlotLife{.leave = kKeep, .world_ending = kKeep, .clear = kKeep}> departing_{
      *this};
  // bots_ is the slots of the bots the mod added.
  PerSlot<std::monostate, SlotLife{.leave = kKeep, .world_ending = kUndo, .clear = kUndo}> bots_{
      *this, [this](int32_t slot, std::monostate&) { DisconnectBot(slot); }};
};

}  // namespace modlock::wasm
