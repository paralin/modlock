#pragma once

#include <array>
#include <cstdint>
#include <map>
#include <optional>
#include <string>
#include <string_view>

#include "src/wasm/players/players.pb.h"
#include "try.h"
#include "wasm/combat/modifier_holds.h"
#include "wasm/core/module.h"
#include "wasm/core/sources.h"
#include "wasm/host_service.gen.h"
#include "wasm/players/roster.h"
#include "wasm/world/sight.h"
#include "wasm/world/world.h"

namespace modlock::wasm {

class GameServices;

// Camera answers a mod's calls on its players' cameras: spectating, watching
// a target in its own view or from behind it, roaming free, looking through
// a camera entity, moving the camera and clearing the moves. It tells the
// host-wide hooks which hero each watching player follows and where a player
// on a camera entity sees from, and returns every camera to its hero when
// the mod stops. CameraView.tla specifies the views and their transitions:
// every call leaves the view it finds, and a call that fails leaves the view
// as it was.
class Camera final : public Module, public CameraCalls {
 public:
  // services, sight, players, world and modifiers outlive the camera.
  Camera(GameServices& services, Sight& sight, Roster& players, World& world,
         ModifierHolds& modifiers)
      : services_(services),
        sight_(sight),
        players_(players),
        world_(world),
        modifiers_(modifiers),
        registered_(sight.Cameras(), this) {}

  Result<> Spectate(const players::PlayerRequest& request) override;
  Result<> Watch(const players::WatchRequest& request) override;
  Result<> FreeCamera(const players::FreeCameraRequest& request) override;
  Result<entities::EntityResponse> OpenEntityCamera(
      const players::EntityCameraRequest& request) override;
  Result<> MoveEntityCamera(const players::MoveEntityCameraRequest& request) override;
  Result<> MoveCamera(const players::CameraOptions& request) override;
  Result<> ClearCamera(const players::ClearCameraRequest& request) override;
  Result<> Unwatch(const players::PlayerRequest& request) override;

  // Frame closes each entity camera whose entity is gone, and keeps the
  // controls of the heroes whose cameras asked to keep them.
  void Frame() override;

  // WorldEnding forgets the entity cameras, which the engine frees with the
  // world.
  void WorldEnding() override;

  // Leave forgets the hero the slot's player watched, and removes their
  // entity camera.
  void Leave(int32_t slot) override;

  // Clear returns every watching player's camera, and every player on an
  // entity camera, to their hero.
  void Clear() override;

  // WatchedSlot returns the slot of the player whose hero the player in slot
  // watches, or none.
  std::optional<int32_t> WatchedSlot(int32_t slot) const;

  // ViewOrigin returns where the player in slot sees from when the camera
  // moved it away from their hero, or none. The engine sends the player what
  // is visible from there. It runs in the transmit pass, so it only reads
  // what the camera recorded.
  std::optional<std::array<float, 3>> ViewOrigin(int32_t slot) const;

 private:
  // EntityView is one player's open entity camera: the camera entity the
  // client renders through, the lead camera that cuts to it on the first
  // frame, the hold on the stock override modifier that routes the client's
  // view through them, and where the player sees from.
  struct EntityView {
    // camera is intro_camera, which the client renders through while the
    // override holds.
    uint32_t camera = 0;
    // lead is pre_intro_camera, which the client renders through for the
    // override's first moments, or none when the view blends in.
    std::optional<uint32_t> lead;
    // held_pawn is the hero that holds the override itself, when the player
    // hold could not take it; otherwise the player hold carries it across
    // respawns.
    std::optional<uint32_t> held_pawn;
    // keep_controls clears the movement freeze the override sets on the hero.
    bool keep_controls = false;
    // origin is where the camera sits, which the view-origin hook reports.
    std::array<float, 3> origin{};
  };

  // LeaveView returns the slot's player from a watch, the free camera or an
  // entity camera to their hero, so the next camera call starts from it.
  Result<> LeaveView(int32_t slot);
  // ReturnToHero returns the slot's player from a watch or the free camera to
  // their hero, leaving an entity camera open.
  Result<> ReturnToHero(int32_t slot);

  // CreateCamera creates one point_camera named name at the request's pose,
  // which only the request's player receives.
  Result<uint32_t> CreateCamera(const players::EntityCameraRequest& request, std::string_view name);

  // Hold takes the override for the request's player: the player hold, or
  // else a hold on the hero itself, whose handle it returns.
  Result<std::optional<uint32_t>> Hold(int32_t slot, uint32_t pawn);

  // Place changes view's cameras to each of the position, facing and field
  // of view that is present.
  Result<> Place(EntityView& view, const geometry::Vec3* position,
                 const geometry::EulerAngles* facing, std::optional<float> fov);

  // Close removes the slot's entity camera, if one is open: it releases the
  // hold, takes the override off the hero and removes the cameras.
  void Close(int32_t slot);

  // RemoveCameras removes view's camera entities.
  void RemoveCameras(const EntityView& view);

  // FreezeControls sets the movement freeze on the slot's hero when freeze
  // is set, and clears it otherwise.
  void FreezeControls(int32_t slot, bool freeze);

  // ObserveFrom binds slot's camera, as Watch and FreeCamera do, sets its
  // observer mode and target and replicates them, and returns the camera pawn.
  Result<void*> ObserveFrom(int32_t slot, uint8_t mode, uint32_t target);

  GameServices& services_;
  Sight& sight_;
  Roster& players_;
  // world_ creates and removes the camera entities.
  World& world_;
  // modifiers_ holds the override modifier for each entity camera.
  ModifierHolds& modifiers_;
  // watched_ maps each player Watch points at a hero to that hero's entity
  // handle, until another camera call or Unwatch. A player watching a hero
  // inside an apart game receives that game's heroes.
  std::map<int32_t, uint32_t> watched_;
  // views_ is each player's open entity camera, by slot, which the
  // view-origin hook reads in the transmit pass.
  std::array<std::optional<EntityView>, gameinterop::kMaxPlayerSlots> views_;
  Registration<Camera> registered_;
};

}  // namespace modlock::wasm
