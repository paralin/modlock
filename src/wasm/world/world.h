#pragma once

#include <google/protobuf/repeated_field.h>

#include <array>
#include <cstdint>
#include <memory>
#include <optional>
#include <span>
#include <string>

#include "modlock/engine_host.h"
#include "modlock/gameinterop/keyvalues.h"
#include "modlock/gameinterop/world_entities.h"
#include "modlock/render/world_effect_seam.h"
#include "src/wasm/entities/entities.pb.h"
#include "src/wasm/fields/fields.pb.h"
#include "src/wasm/npcs/npcs.pb.h"
#include "src/wasm/objects/objects.pb.h"
#include "src/wasm/players/players.pb.h"
#include "src/wasm/wasm.pb.h"
#include "try.h"
#include "wasm/core/lifetime.h"
#include "wasm/core/module.h"
#include "wasm/core/sources.h"
#include "wasm/host_service.gen.h"
#include "wasm/world/bots.h"
#include "wasm/world/placed.h"
#include "wasm/world/sight.h"

namespace modlock::wasm {

class GameServices;

// World is what a mod placed in the loaded world and who may see it: its
// objects (models, text, particles and fog), the entities, units and pickups
// it created, the bots it added, and their audiences. It builds the world's
// entity operations on first use and lends them to the other modules as their
// WorldSource. It removes everything the mod placed when the world ends or the
// mod stops, and the transmit hook reads the audiences through its
// TransmitSource while the world lives.
class World final : public Module, public WorldSource, private TransmitSource, public WorldCalls {
 public:
  // services, sight and engine outlive the world; the host owns the engine.
  World(GameServices& services, Sight& sight, EngineHost* engine)
      : services_(services),
        sight_(sight),
        engine_(engine),
        registered_(sight.Transmitters(), this) {}

  // Entities returns this world's entity operations, building them on first
  // use.
  Result<gameinterop::WorldEntities*> Entities() override;

  // Loaded returns the world's entity operations when they are built, or
  // null, for a release that has nothing to undo in a world never touched.
  gameinterop::WorldEntities* Loaded() { return entities_ ? &*entities_ : nullptr; }

  // StartContentAddon names the content addon of the mod that starts, which
  // CreateEntity writes in place of {addon} in a text key value, and
  // CreateModel and CreateParticle in a resource path, so a world panel names
  // its layout as file://{resources}/layout/{addon}/panel.xml and a model its
  // resource as models/{addon}/pawn.vmdl.
  void StartMod(std::string mod, std::string addon) {
    mod_ = std::move(mod);
    addon_ = std::move(addon);
  }

  // Mod returns the running mod's slug, and Addon returns its content addon.
  const std::string& Mod() const { return mod_; }
  const std::string& Addon() const { return addon_; }

  // WithAddon returns text with the mod's content addon in place of each
  // {addon}.
  std::string WithAddon(std::string text) const;

  // Departing reports whether a bot the mod removed still holds its slot.
  bool Departing() { return bots_.Departing(); }

  // The typed calls serve the other modules and the mod's own calls below.
  // CreateEntity creates target with key_values, runs prepare on it before it
  // spawns, sends it to every client past the game's own rule when
  // transmit_always is set, and returns its handle.
  Result<uint32_t> CreateEntity(const gameinterop::WorldEntities::Target& target,
                                std::span<const gameinterop::EntityKeyValue> key_values,
                                const gameinterop::WorldEntities::Prepare& prepare = {},
                                bool transmit_always = false);

  // FireInput sends an entity input as a map's output would and returns
  // whether the entity is still there.
  Result<bool> FireInput(uint32_t entity, const std::string& input,
                         const std::optional<gameinterop::EntityValue>& value,
                         std::optional<uint32_t> activator = {});

  // RemoveEntity removes an entity the mod created and returns whether it was
  // still there.
  Result<bool> RemoveEntity(uint32_t entity);

  // ShowEntityOnlyTo sends an entity the mod created only to the players in
  // the slot bits.
  Result<> ShowEntityOnlyTo(uint32_t entity, uint64_t slots);

  using Vector = std::array<float, 3>;

  // MoveEntity places a live entity, leaving each absent part of its pose.
  static Result<> MoveEntity(uint32_t entity, const std::optional<Vector>& position,
                             const std::optional<Vector>& facing,
                             const std::optional<Vector>& velocity = {});

  // The object calls.
  Result<objects::ObjectResponse> CreateModel(const objects::ModelOptions& request) override;
  Result<objects::ObjectResponse> CreateText(const objects::TextOptions& request) override;
  Result<objects::ObjectResponse> CreateParticle(const objects::ParticleOptions& request) override;
  Result<objects::ObjectResponse> CreateFog(const objects::FogOptions& request) override;
  Result<> MoveObject(const objects::MoveObjectRequest& request) override;
  Result<> SetText(const objects::SetTextRequest& request) override;
  Result<> SetObjectHidden(const objects::SetObjectHiddenRequest& request) override;
  Result<> ShowObjectOnlyTo(const objects::ShowObjectOnlyToRequest& request) override;
  Result<> ShowObjectToAll(const objects::ObjectRequest& request) override;
  Result<> RemoveObject(const objects::ObjectRequest& request) override;
  Result<entities::EntityResponse> ObjectEntity(const objects::ObjectRequest& request) override;

  // The bot calls.
  Result<players::BotResponse> AddBot(const players::BotOptions& request) override;
  Result<> RemoveBot(const players::PlayerRequest& request) override;

  // Precache loads heroes and resources before the mod places them.
  Result<> Precache(const PrecacheOptions& request) override;

  // The entity calls.
  Result<entities::EntityResponse> CreateEntity(const entities::EntityOptions& request) override;
  Result<entities::AliveResponse> FireInput(const entities::FireInputRequest& request) override;
  Result<entities::AliveResponse> RemoveEntity(const entities::EntityRequest& request) override;
  Result<> SetEntityHidden(const entities::SetEntityHiddenRequest& request) override;
  Result<> ShowEntityOnlyTo(const entities::ShowEntityOnlyToRequest& request) override;
  Result<> ShowEntityToAll(const entities::EntityRequest& request) override;
  Result<> MoveEntity(const entities::MoveEntityRequest& request) override;
  Result<> PushEntity(const entities::PushEntityRequest& request) override;
  Result<entities::EntitiesResponse> FindEntities(
      const entities::FindEntitiesRequest& request) override;
  Result<entities::EntitiesResponse> FindEntitiesByName(
      const entities::FindEntitiesByNameRequest& request) override;
  Result<entities::CountResponse> RemoveEntities(
      const entities::RemoveEntitiesRequest& request) override;
  Result<> ClearMap() override;

  // The unit and pickup calls.
  Result<npcs::NpcResponse> SpawnNpc(const npcs::NpcOptions& request) override;
  Result<npcs::NpcStateResponse> ReadNpc(const npcs::NpcRequest& request) override;
  Result<entities::AliveResponse> MoveNpc(const npcs::MoveNpcRequest& request) override;
  Result<entities::AliveResponse> SetNpcHealth(const npcs::SetNpcHealthRequest& request) override;
  Result<entities::AliveResponse> RemoveNpc(const npcs::NpcRequest& request) override;
  Result<entities::PickupResponse> CreatePickup(
      const entities::CreatePickupRequest& request) override;
  Result<entities::AliveResponse> PickupPresent(const entities::PickupRequest& request) override;
  Result<entities::AliveResponse> RemovePickup(const entities::PickupRequest& request) override;

  // Frame drops the audiences of gone entities, releases ended effects and
  // finishes the units spawned this frame together.
  void Frame() override;

 private:
  // AfterWorldEnding forgets the world's entity operations, and the effects
  // the engine frees with the world.
  void AfterWorldEnding() override;

  // Withhold removes from set the objects and entities the mod keeps from
  // set's player.
  void Withhold(gameinterop::TransmitSet& set, const Sight& sight) override;

  // Keep stores a created object and returns its response.
  Result<objects::ObjectResponse> Keep(PlacedThing::Body object);

  // TeamFull says that team has no room for a bot, or nothing when it has or
  // the count is unknown. The game refuses such a bot without giving a reason.
  std::optional<std::string> TeamFull(int32_t team);

  // Disconnect disconnects the client in slot, a bot the mod removed.
  Result<> Disconnect(int32_t slot);

  // WriteBeforeSpawn returns the preparation that stores fields on an entity
  // the world creates, before it spawns and is networked. fields must outlive
  // the creation.
  gameinterop::WorldEntities::Prepare WriteBeforeSpawn(
      const google::protobuf::RepeatedPtrField<fields::FieldWrite>& fields);

  GameServices& services_;
  Sight& sight_;
  EngineHost* engine_;
  // mod_ is the running mod's slug, and addon_ is its content addon.
  std::string mod_;
  std::string addon_;
  // entities_ creates and steers entities in the loaded world, built on first
  // use and dropped with the world.
  std::optional<gameinterop::WorldEntities> entities_;
  // spawned_ is true until the placement of the units spawned this frame
  // finishes.
  bool spawned_ = false;

  // The members below release in reverse: the placed things, the fog
  // controller, the bots, then the scales.

  // scaled_ holds the scale each entity the mod rescaled but did not create,
  // such as a hero, had before the mod's first SetAbsScale. A stop puts it
  // back, so the next mod in the game starts from the game's own sizes. A
  // handle whose entity is gone no longer resolves, so a reused index keeps
  // its own scale.
  PerEntity<float, WorldLife{.world_ending = kDrop, .clear = kUndo}> scaled_{
      *this, [this](uint32_t entity, float& scale) {
        if (entities_) {
          static_cast<void>(entities_->FireInput(entity, "SetAbsScale", scale));
        }
      }};
  // bots_ is the bots the mod added; only the engine removes their
  // connections.
  Bots bots_{*this, [this](int32_t slot) { return Disconnect(slot); }};
  // fog_ is the world's fog controller, which the fog objects need; it is
  // created with the first.
  Single<std::unique_ptr<render::WorldEffect>, WorldLife{.world_ending = kUndo, .clear = kUndo}>
      fog_{*this, [](auto& controller) { controller->Remove(); }};
  // placed_ is the mod's objects, entities, units and pickups, and who
  // receives them.
  Placed placed_{*this, [this](uint32_t entity) {
                   if (entities_) {
                     static_cast<void>(entities_->RemoveEntity(entity));
                   }
                 }};
  Registration<TransmitSource> registered_;
};

}  // namespace modlock::wasm
