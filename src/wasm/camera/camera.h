#pragma once

#include <array>
#include <cstdint>
#include <expected>
#include <map>
#include <optional>
#include <string>
#include <string_view>

#include "src/wasm/players/players.pb.h"
#include "wasm/core/hook_sources.h"
#include "wasm/core/lifetime.h"
#include "wasm/core/module.h"
#include "wasm/host_service.gen.h"
#include "wasm/modifiers/modifier_holds.h"
#include "wasm/players/roster.h"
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
class Camera final : public Module, private CameraSource, public CameraCalls {
 public:
  // services, players, world and modifiers outlive the camera. The camera
  // registers as a camera source while it lives.
  Camera(GameServices& services, Roster& players, World& world, ModifierHolds& modifiers);
  ~Camera() override;

  Camera(const Camera&) = delete;
  Camera& operator=(const Camera&) = delete;

  std::expected<void, std::string> Spectate(const players::PlayerRequest& request) override;
  std::expected<void, std::string> Watch(const players::WatchRequest& request) override;
  std::expected<void, std::string> FreeCamera(const players::FreeCameraRequest& request) override;
  std::expected<entities::EntityResponse, std::string> OpenEntityCamera(
      const players::EntityCameraRequest& request) override;
  std::expected<void, std::string> MoveEntityCamera(
      const players::MoveEntityCameraRequest& request) override;
  std::expected<void, std::string> MoveCamera(const players::CameraOptions& request) override;
  std::expected<void, std::string> ClearCamera(const players::ClearCameraRequest& request) override;
  std::expected<void, std::string> Unwatch(const players::PlayerRequest& request) override;

  // Frame closes each entity camera whose entity is gone, and keeps the
  // controls of the heroes whose cameras asked to keep them.
  void Frame() override;

  // AfterClear returns every watching player's camera to their hero.
  void AfterClear() override;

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
    // mount is the model that both cameras ride. The client draws a model that
    // moves every tick in each frame between the ticks, and what is parented
    // to it with it, but a camera by itself moves only on the ticks, so it
    // shakes against what it films. Without a mount the cameras still render.
    std::optional<uint32_t> mount;
    // held_pawn is the hero that holds the override itself, when the player
    // hold could not take it; otherwise the player hold carries it across
    // respawns.
    std::optional<uint32_t> held_pawn;
    // keep_controls clears the movement freeze the override sets on the hero.
    bool keep_controls = false;
    // origin is where the camera sits, which the view-origin hook reports.
    std::array<float, 3> origin{};
  };

  std::optional<int32_t> WatchedSlot(int32_t slot) const override;
  std::optional<std::array<float, 3>> ViewOrigin(int32_t slot) const override;

  // LeaveView returns the slot's player from a watch, the free camera or an
  // entity camera to their hero, so the next camera call starts from it.
  std::expected<void, std::string> LeaveView(int32_t slot);
  // ReturnToHero returns the slot's player from a watch or the free camera to
  // their hero, leaving an entity camera open.
  std::expected<void, std::string> ReturnToHero(int32_t slot);

  // CreateCamera creates one point_camera named name at the request's pose,
  // which only the request's player receives.
  std::expected<uint32_t, std::string> CreateCamera(const players::EntityCameraRequest& request,
                                                    std::string_view name);

  // CreateMount creates the model that view's cameras ride, at the request's
  // pose, and parents them to it. A view it fails keeps cameras that stand by
  // themselves.
  std::expected<uint32_t, std::string> CreateMount(const players::EntityCameraRequest& request,
                                                   const EntityView& view);

  // Hold takes the override for the request's player: the player hold, or
  // else a hold on the hero itself, whose handle it returns.
  std::expected<std::optional<uint32_t>, std::string> Hold(int32_t slot, uint32_t pawn);

  // CreateCameras creates the request's camera and, unless the view blends in,
  // the lead camera that cuts to it.
  std::expected<EntityView, std::string> CreateCameras(const players::EntityCameraRequest& request);

  // Adjust moves the slot's open cameras to the request's pose, and gives or
  // takes the controls as it asks.
  std::expected<void, std::string> Adjust(int32_t slot, EntityView& view,
                                          const players::EntityCameraRequest& request);

  // MoveOne moves and turns one entity, a mount or a camera, to each of the
  // position and facing that is present.
  std::expected<void, std::string> MoveOne(uint32_t handle, const geometry::Vec3* position,
                                           const geometry::EulerAngles* facing);

  // SetFov writes the field of view of view's cameras and replicates it.
  std::expected<void, std::string> SetFov(const EntityView& view, float fov);

  // Place changes view's cameras to each of the position, facing and field
  // of view that is present.
  std::expected<void, std::string> Place(EntityView& view, const geometry::Vec3* position,
                                         const geometry::EulerAngles* facing,
                                         std::optional<float> fov);

  // Close removes the slot's entity camera, if one is open: it releases the
  // hold, takes the override off the hero and removes the cameras.
  void Close(int32_t slot) { views_.Release(slot); }

  // CloseView releases view's hold, takes the override off the hero and
  // removes its cameras.
  void CloseView(int32_t slot, const EntityView& view);

  // RemoveCameras removes view's camera entities and their mount.
  void RemoveCameras(const EntityView& view);

  // FreezeControls sets the movement freeze on the slot's hero when freeze
  // is set, and clears it otherwise.
  void FreezeControls(int32_t slot, bool freeze);

  // ObserveFrom binds slot's camera, as Watch and FreeCamera do, sets its
  // observer mode and target and replicates them, and returns the camera pawn.
  std::expected<void*, std::string> ObserveFrom(int32_t slot, uint8_t mode, uint32_t target);

  GameServices& services_;
  Roster& players_;
  // world_ creates and removes the camera entities.
  World& world_;
  // modifiers_ holds the override modifier for each entity camera.
  ModifierHolds& modifiers_;
  // watched_ maps each player Watch points at a hero to that hero's entity
  // handle, until another camera call or Unwatch. A player watching a hero
  // inside an apart game receives that game's heroes.
  PerSlot<uint32_t, SlotLife{.leave = kDrop, .world_ending = kKeep, .clear = kDrop}> watched_{
      *this};
  // views_ is each player's open entity camera, by slot, which the
  // view-origin hook reads in the transmit pass.
  PerSlot<EntityView, SlotLife{.leave = kUndo, .world_ending = kDrop, .clear = kUndo}> views_{
      *this, [this](int32_t slot, EntityView& view) { CloseView(slot, view); }};
};

}  // namespace modlock::wasm
