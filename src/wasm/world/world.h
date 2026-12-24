#pragma once

#include <google/protobuf/repeated_field.h>

#include <cstdint>
#include <map>
#include <memory>
#include <optional>
#include <set>
#include <string>
#include <variant>

#include "modlock/engine_host.h"
#include "modlock/gameinterop/world_entities.h"
#include "modlock/render/world_effect_game_factory.h"
#include "modlock/render/world_text_game_factory.h"
#include "src/wasm/entities/entities.pb.h"
#include "src/wasm/fields/fields.pb.h"
#include "src/wasm/npcs/npcs.pb.h"
#include "src/wasm/objects/objects.pb.h"
#include "src/wasm/players/players.pb.h"
#include "src/wasm/wasm.pb.h"
#include "try.h"
#include "wasm/core/module.h"
#include "wasm/core/sources.h"
#include "wasm/host_service.gen.h"
#include "wasm/world/sight.h"
#include "wasm/world/visibility.h"

namespace modlock::wasm {

class GameServices;

// World is what a mod placed in the loaded world and who may see it: its
// objects (models, text, particles and fog), the entities, units and pickups
// it created, the bots it added, and their audiences. It builds the world's
// entity operations on first use and lends them to the other modules as their
// WorldSource. Clear and WorldEnding remove everything the mod placed, so a
// stopped or reloaded mod leaves nothing behind, and the transmit hook reads
// the audiences through its TransmitSource while the world lives.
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
  void StartContentAddon(std::string addon) { addon_ = std::move(addon); }

  // Addon returns the running mod's content addon.
  const std::string& Addon() const { return addon_; }

  // WithAddon returns text with the mod's content addon in place of each
  // {addon}.
  std::string WithAddon(std::string text) const;

  // Departing reports whether a bot the mod removed still holds its slot.
  // The engine finishes the disconnect of a client it is processing after
  // the call returns, so the slot can stay held for a moment.
  bool Departing();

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

  // WorldEnding removes what the mod placed and forgets the world's
  // entities, which the engine frees with the world.
  void WorldEnding() override;

  // Leave forgets what the slot's player was shown or kept from.
  void Leave(int32_t slot) override;

  // Clear removes what the mod placed and puts back the scale of each entity
  // it rescaled but did not create.
  void Clear() override;

 private:
  // Object is one world object the mod created.
  using Object =
      std::variant<std::unique_ptr<render::WorldEffect>, std::unique_ptr<render::WorldTextEntity>>;

  // Withhold removes from set the objects and entities the mod keeps from
  // set's player.
  void Withhold(gameinterop::TransmitSet& set, const Sight& sight) override;

  // Keep stores a created object and returns its response.
  objects::ObjectResponse Keep(Object object);

  // FindObject returns the mod's object id.
  Result<Object*> FindObject(uint32_t id);

  // ObjectHandle returns the entity handle of the mod's object id now, or
  // nothing.
  std::optional<uint32_t> ObjectHandle(uint32_t id) const;

  // WriteBeforeSpawn returns the preparation that stores fields on an entity
  // the world creates, before it spawns and is networked. fields must outlive
  // the creation.
  gameinterop::WorldEntities::Prepare WriteBeforeSpawn(
      const google::protobuf::RepeatedPtrField<fields::FieldWrite>& fields);

  // RemoveWorld removes the objects, units and bots.
  void RemoveWorld();

  // Depart records that the bot in slot was disconnected.
  void Depart(int32_t slot);

  GameServices& services_;
  Sight& sight_;
  EngineHost* engine_;
  // addon_ is the running mod's content addon.
  std::string addon_;
  // entities_ creates and steers entities in the loaded world, built on first
  // use and dropped with the world.
  std::optional<gameinterop::WorldEntities> entities_;
  std::map<uint32_t, Object> objects_;
  uint32_t next_object_ = 1;
  // fog_ is the world's fog controller, which the fog objects need; it is
  // created with the first and removed after the objects.
  std::unique_ptr<render::WorldEffect> fog_;
  // visibility_ is who receives the mod's objects and entities.
  Visibility visibility_;
  // created_ are the entities, units and pickups the mod created, and
  // spawned_ is true until the units' placement finishes.
  std::set<uint32_t> created_;
  bool spawned_ = false;
  // scaled_ maps each entity the mod rescaled but did not create, such as a
  // hero, to the scale it had before the mod's first SetAbsScale; Clear puts
  // it back, so the next mod in the game starts from the game's own sizes.
  std::map<uint32_t, float> scaled_;
  // bots_ is the slots of the bots the mod added.
  std::set<int32_t> bots_;
  // departing_ maps each removed bot's slot to its connection generation
  // until the slot empties or another connection takes it.
  std::map<int32_t, uint32_t> departing_;
  Registration<TransmitSource> registered_;
};

}  // namespace modlock::wasm
